package main

import (
	"bufio"
	"context"
	"flag"
	"fmt"
	"io"
	"os"
	"strings"
	"text/tabwriter"
	"time"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/workspace"
)

func init() {
	registerCLI("llm", "usage.llm", llmCLI)
	registerCLI("egress", "usage.egress", func(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
		if len(args) < 1 {
			return errUsage
		}
		return egressCLI(ctx, m, args[0], args[1:], out)
	})
}

func llmCLI(ctx context.Context, m *workspace.Manager, args []string, out io.Writer) error {
	if len(args) == 1 && args[0] == "status" {
		return printStatus(egress.Status(ctx, llm.FromEnv(os.Getenv)), out)
	}
	if len(args) >= 2 && args[0] == "consent" {
		return consentCLI(ctx, m, args[1], args[2:], out)
	}
	return errUsage
}

func printStatus(st egress.StatusReport, out io.Writer) error {
	if st.EnvProvider != "" {
		fmt.Fprintf(out, i18n.T("llm.env_first"), st.EnvProvider)
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("llm.status_header"))
	for _, p := range st.Providers {
		ok := i18n.T("llm.yes")
		if !p.Available {
			ok = i18n.T("llm.no")
		}
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\n", p.Name, ok, llmDestination(p.Name, p.Destination), providerReason(st, p))
	}
	if err := tw.Flush(); err != nil {
		return err
	}
	c := st.ClaudeCLI
	if c.Installed {
		fmt.Fprintf(out, i18n.T("llm.cli_line"), c.Path, c.Version, c.LoggedIn, c.AuthMethod, c.Subscription)
	}
	return nil
}

// providerReason words why a provider cannot be used in the CLI's language.
// The CLI words it from the build, the provider, the environment switch and
// the CLI error kind rather than passing the server's Reason through.
func providerReason(st egress.StatusReport, p egress.ProviderInfo) string {
	if p.Available {
		return ""
	}
	if st.EnvProvider == llm.ProviderGateway && !llm.GatewayInBuild {
		return llm.ErrGatewayRefused.Error() // same words as the server's status
	}
	if st.EnvProvider == llm.ProviderNone {
		return i18n.T("llm.env_off")
	}
	switch p.Name {
	case llm.ProviderClaudeCLI:
		switch {
		case !st.ClaudeCLI.Installed || st.ClaudeCLI.ErrorCode == llm.CLIErrNotFound:
			return i18n.T("llm.cli_missing")
		case st.ClaudeCLI.ErrorCode == llm.CLIErrUnreadable:
			return i18n.T("llm.cli_unreadable")
		default:
			return i18n.T("llm.cli_signed_out")
		}
	case llm.ProviderAnthropic:
		return i18n.T("llm.reason_key")
	case llm.ProviderGateway:
		return i18n.T("llm.reason_gateway")
	}
	return p.Reason
}

// llmDestination: the claude CLI's destination is stored in one fixed wording
// (consent compares it; older consents hold a Korean one), so the CLI shows
// it in its own language.
func llmDestination(provider, dest string) string {
	if provider == llm.ProviderClaudeCLI {
		return i18n.T("llm.dest_claudecli")
	}
	return dest
}

func consentCLI(ctx context.Context, m *workspace.Manager, wsRef string, flags []string, out io.Writer) error {
	fs := flag.NewFlagSet("llm consent", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	by := fs.String("by", os.Getenv("USER"), "who agrees")
	revoke := fs.Bool("revoke", false, "withdraw consent")
	yes := fs.Bool("yes", false, "record consent without asking (non-interactive)")
	if err := fs.Parse(flags); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	ws, err := m.Open(ctx, wsRef)
	if err != nil {
		return err
	}
	if *revoke {
		if err := egress.Revoke(ctx, ws.DB()); err != nil {
			return err
		}
		fmt.Fprintln(out, i18n.T("llm.revoked"))
		return nil
	}
	s, err := egress.Load(ctx, ws.DB())
	if err != nil {
		return err
	}
	if egress.GatewayRefused(s) {
		return llm.ErrGatewayRefused // nothing this build could send: don't preview or ask
	}
	if s.Effective() == llm.ProviderNone {
		return egress.ErrNoProvider // nothing to agree to: no preview with empty fields, don't ask (oss-r5 S5)
	}
	p, err := egress.Preview(ctx, ws.DB(), egress.PreviewRequest{Point: llm.L6})
	if err != nil {
		return err
	}
	printPreview(p, out)
	if !*yes {
		fmt.Fprint(out, i18n.T("llm.ask_consent"))
		if !askYes(ctx, consentInput) {
			fmt.Fprintln(out)
			return errNotConsented
		}
	}
	c, err := egress.Give(ctx, ws.DB(), *by, time.Now())
	if err != nil {
		return err
	}
	fmt.Fprintf(out, i18n.T("llm.consented"), c.At, c.By, c.Provider, llmDestination(c.Provider, c.Destination))
	return nil
}

// consentInput is where `llm consent` reads the answer (tests replace it).
var consentInput io.Reader = os.Stdin

// errNotConsented ends `llm consent` with a non-zero exit when the answer is not yes.
var errNotConsented error = notConsented{}

// notConsented words itself when printed, in the language set after start.
type notConsented struct{}

func (notConsented) Error() string { return i18n.T("llm.not_consented") }

// askYes reads one line and reports whether it is y or yes (any case). An
// empty line, any other answer, EOF or Ctrl-C (ctx cancelled) is a no.
func askYes(ctx context.Context, in io.Reader) bool {
	line := make(chan string, 1)
	go func() {
		s, _ := bufio.NewReader(in).ReadString('\n')
		line <- s
	}()
	select {
	case <-ctx.Done():
		return false
	case s := <-line:
		a := strings.ToLower(strings.TrimSpace(s))
		return a == "y" || a == "yes"
	}
}

func printPreview(p egress.PreviewResult, out io.Writer) {
	fmt.Fprintf(out, i18n.T("llm.preview_head"), p.Provider, llmDestination(p.Provider, p.Destination), p.Model, p.Point)
	fmt.Fprintf(out, i18n.T("llm.preview_size"), p.Evidence, len(p.Refused), p.EstInputTokens+p.EstOutputTokens, p.EstCostUSD)
	shares := make([]string, 0, len(p.Sources))
	for _, s := range p.Sources {
		shares = append(shares, fmt.Sprintf("%s %.0f%%", s.Kind, s.Ratio*100))
	}
	if len(shares) > 0 {
		fmt.Fprintf(out, i18n.T("llm.preview_sources"), strings.Join(shares, " · "))
	}
	for i, s := range p.Samples {
		fmt.Fprintf(out, i18n.T("llm.preview_sample"), i+1, s.Masked, s.Text)
	}
	printCostly(p.CostlyPoints, out)
}

// printCostly names every Opus-tier point that is on, with how to turn one off.
func printCostly(points []egress.CostlyPoint, out io.Writer) {
	if len(points) == 0 {
		return
	}
	names := make([]string, 0, len(points))
	for _, c := range points {
		names = append(names, fmt.Sprintf("%s (%s)", c.Point, i18n.T("llm.point."+string(c.Point))))
	}
	fmt.Fprintf(out, "\n"+i18n.T("llm.preview_costly"), strings.Join(names, " · "), points[0].Point)
}

func egressCLI(ctx context.Context, m *workspace.Manager, wsRef string, flags []string, out io.Writer) error {
	fs := flag.NewFlagSet("egress", flag.ContinueOnError)
	fs.SetOutput(io.Discard)
	fromS := fs.String("from", "", "first day YYYY-MM-DD")
	toS := fs.String("to", "", "last day YYYY-MM-DD")
	asCSV := fs.Bool("csv", false, "print CSV")
	if err := fs.Parse(flags); err != nil || fs.NArg() > 0 {
		return errUsage
	}
	from, to, err := dayRange(*fromS, *toS)
	if err != nil {
		return err
	}
	ws, err := m.Open(ctx, wsRef)
	if err != nil {
		return err
	}
	rows, err := egress.List(ctx, ws.DB(), from, to, 0)
	if err != nil {
		return err
	}
	if *asCSV {
		return egress.WriteCSV(out, rows)
	}
	if len(rows) == 0 {
		fmt.Fprintln(out, i18n.T("egress.none"))
		return nil
	}
	tw := tabwriter.NewWriter(out, 0, 0, 2, ' ', 0)
	fmt.Fprintln(tw, i18n.T("egress.header"))
	for _, r := range rows {
		fmt.Fprintf(tw, "%s\t%s\t%s\t%s\t%d\t%d\t%d\t%v\t%s\n", r.At, r.Point, r.Provider, r.Model, len(r.EvidenceIDs), r.Bytes, r.Redactions.Total, r.OK, r.SHA256[:12])
	}
	return tw.Flush()
}

func dayRange(from, to string) (time.Time, time.Time, error) {
	var a, b time.Time
	var err error
	if from != "" {
		if a, err = time.ParseInLocation("2006-01-02", from, time.Local); err != nil {
			return a, b, fmt.Errorf("--from: %w", err)
		}
	}
	if to != "" {
		if b, err = time.ParseInLocation("2006-01-02", to, time.Local); err != nil {
			return a, b, fmt.Errorf("--to: %w", err)
		}
	}
	return a, b, nil
}
