// Command atlas runs the standalone atlas app: a local web server on
// 127.0.0.1 with the UI embedded and SQLite storage. With ATLAS_MODE=witems it
// instead serves the Witems app handler (manifest, static remote) on :8080.
package main

import (
	"context"
	"encoding/json"
	"errors"
	"flag"
	"fmt"
	"log"
	"net"
	"net/http"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"runtime"
	"syscall"
	"time"

	"github.com/forgen-team/atlas/internal/collectnow"
	"github.com/forgen-team/atlas/internal/config"
	httpapi "github.com/forgen-team/atlas/internal/http"
	"github.com/forgen-team/atlas/internal/i18n"
	"github.com/forgen-team/atlas/internal/store"
	"github.com/forgen-team/atlas/internal/webui"
	"github.com/forgen-team/atlas/internal/workspace"
)

// version is set at build time (-ldflags "-X main.version=...").
var version = "dev"

// Set from init by main_witems.go (built with -tags witems); nil otherwise,
// so a build without the tag has no Witems app mode and no Witems link.
var (
	// witemsApp sets the Witems app mode's dependencies (ATLAS_MODE=witems).
	witemsApp func(deps *httpapi.RouterDependencies, app config.Witems, m *workspace.Manager, appDB *store.SQLiteStore)
	// standaloneLink adds the standalone app's Witems link (sending the full
	// copy, also at the end of 지금 모으기).
	standaloneLink func(deps *httpapi.RouterDependencies, m *workspace.Manager)
)

// errNoAppMode: ATLAS_MODE=witems on a build without the witems tag.
var errNoAppMode = errors.New("ATLAS_MODE=witems needs a build with -tags witems")

// openPath is added to the address the browser opens (`atlas init` picks its workspace).
var openPath string

func main() {
	setMemoryLimit()
	setLang(os.Args[1:])
	cfg := config.Load()
	showVersion := flag.Bool("version", false, i18n.T("flag.version"))
	flag.IntVar(&cfg.Port, "port", cfg.Port, i18n.T("flag.port", config.DefaultPort))
	flag.StringVar(&cfg.DataDir, "data-dir", cfg.DataDir, i18n.T("flag.data_dir"))
	noBrowser := flag.Bool("no-browser", false, i18n.T("flag.no_browser"))
	verbose := flag.Bool("v", false, i18n.T("flag.verbose"))
	flag.String("lang", "", i18n.T("flag.lang")) // read by setLang before the flags exist
	parseFlags(os.Args[1:])
	if *verbose {
		store.OnMigrate = func(v string) { log.Printf("applied migration: %s", v) }
	}
	if isMCP(flag.Args()) {
		err := runMCP(cfg, flag.Args()[1:])
		if errors.Is(err, errUsage) {
			if wantsHelp(flag.Args()[1:]) {
				fmt.Println(commandUsage("mcp"))
				return
			}
			fmt.Fprintln(os.Stderr, wrongCall("mcp"))
			os.Exit(2)
		}
		if err != nil {
			fail("atlas mcp: %v", err)
		}
		return
	}
	if isCLI(flag.Args()) {
		err := runCLI(cfg, flag.Args(), os.Stdout)
		if errors.Is(err, errUsage) {
			// -h asked for it (stdout, exit 0); a wrong call gets it on stderr (exit 2)
			if wantsHelp(flag.Args()[1:]) {
				fmt.Println(commandUsage(flag.Arg(0)))
				return
			}
			fmt.Fprintln(os.Stderr, wrongCall(flag.Arg(0)))
			os.Exit(2)
		}
		if err == nil && afterCLI != nil {
			err = afterCLI(cfg)
		}
		if err != nil {
			fail("atlas: %v", err)
		}
		return
	}
	if flag.NArg() > 0 {
		fmt.Fprint(os.Stderr, i18n.T("usage.unknown", flag.Arg(0)))
		os.Exit(2)
	}
	if *showVersion {
		fmt.Println(versionLine())
		return
	}
	if *noBrowser {
		cfg.OpenBrowser = false
	}
	if err := run(cfg); err != nil {
		fail("atlas: %v", err)
	}
}

// parseFlags reads the global flags. -h prints the whole usage on stdout (exit
// 0); a wrong flag prints that one error and where the usage is, not the
// 60-line list (oss-r5 S5).
func parseFlags(args []string) {
	fs := flag.CommandLine
	fs.Init(os.Args[0], flag.ContinueOnError)
	fs.Usage = func() {} // the error is printed by Parse itself; the hint below
	err := fs.Parse(args)
	switch {
	case err == nil:
	case errors.Is(err, flag.ErrHelp):
		fmt.Println(usageText())
		fs.SetOutput(os.Stdout)
		fs.PrintDefaults()
		os.Exit(0)
	default:
		fmt.Fprintln(os.Stderr, i18n.T("usage.flag"))
		os.Exit(2)
	}
}

// fail prints an error for a person — no log timestamp (oss-r4 S2) — and exits 1.
func fail(format string, args ...any) {
	fmt.Fprintf(os.Stderr, format+"\n", args...)
	os.Exit(1)
}

func run(cfg config.Config) error {
	if cfg.Witems.Enabled {
		if witemsApp == nil {
			return errNoAppMode
		}
		if err := cfg.Witems.Validate(); err != nil {
			return err
		}
		cfg.OpenBrowser = false
	}
	ln, existing, err := listenFor(cfg)
	if err != nil {
		return err
	}
	if existing != "" {
		fmt.Println(i18n.T("serve.already_running", existing))
		if cfg.OpenBrowser {
			openBrowser(existing + openPath)
		}
		return nil
	}
	url := "http://" + ln.Addr().String()

	dbPath := filepath.Join(cfg.DataDir, "atlas.db")
	st, err := openApp(cfg)
	if err != nil {
		_ = ln.Close()
		return err
	}
	defer st.Close()
	wsManager := workspace.NewManager(cfg.DataDir, st, jobHandlers(cfg.DataDir), jobWorkers)
	defer func() {
		if err := wsManager.Close(); err != nil {
			log.Printf("close workspaces: %v", err)
		}
	}()

	deps := httpapi.RouterDependencies{Store: st, AppVersion: version, Workspaces: wsManager}
	auditCtx, stopAudit := context.WithCancel(context.Background())
	defer stopAudit()
	if cfg.Witems.Enabled {
		witemsApp(&deps, cfg.Witems, wsManager, st)
	} else {
		deps.UI = webui.Handler()
		startDailyAudit(auditCtx, wsManager)
		deps.CollectNow = &collectnow.Runner{Collect: collectStages}
		if standaloneLink != nil {
			standaloneLink(&deps, wsManager)
		}
	}
	srv := &http.Server{
		Handler:           httpapi.NewRouter(deps),
		ReadHeaderTimeout: 10 * time.Second,
	}
	serveErr := make(chan error, 1)
	go func() { serveErr <- srv.Serve(ln) }()
	warmFeatures(auditCtx, wsManager)

	if cfg.Witems.Enabled {
		log.Printf("atlas %s (app mode) listening on %s, data %s", version, ln.Addr(), dbPath)
	} else {
		fmt.Print(i18n.T("serve.running", url, dbPath))
	}
	if cfg.OpenBrowser {
		openBrowser(url + openPath)
	}

	stop := make(chan os.Signal, 1)
	signal.Notify(stop, syscall.SIGINT, syscall.SIGTERM)
	select {
	case <-stop:
	case err := <-serveErr:
		if err != nil && !errors.Is(err, http.ErrServerClosed) {
			return fmt.Errorf("server: %w", err)
		}
	}
	fmt.Println(i18n.T("serve.stopping"))
	shutdownCtx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	if err := srv.Shutdown(shutdownCtx); err != nil {
		log.Printf("shutdown: %v", err)
	}
	return nil
}

// listenFor binds the Witems app address as given (inside a container), or
// the standalone loopback port.
func listenFor(cfg config.Config) (net.Listener, string, error) {
	if !cfg.Witems.Enabled {
		return listen(cfg.Port)
	}
	ln, err := net.Listen("tcp", cfg.Witems.Addr)
	if err != nil {
		return nil, "", fmt.Errorf("listen %s: %w", cfg.Witems.Addr, err)
	}
	return ln, "", nil
}

// listen binds 127.0.0.1 on the requested port (default 4720). When the
// default port is taken by another running atlas its URL is returned so the
// caller can just open it; when taken by something else a free port is used.
func listen(port int) (net.Listener, string, error) {
	return listenWith(port, config.DefaultPort)
}

// listenWith is listen with the default port given — tests pass a port of
// their own so they never depend on whatever runs on the real default port.
func listenWith(port, defaultPort int) (net.Listener, string, error) {
	explicit := port != 0
	if port == 0 {
		port = defaultPort
	}
	addr := fmt.Sprintf("127.0.0.1:%d", port)
	ln, err := net.Listen("tcp", addr)
	if err == nil {
		return ln, "", nil
	}
	if url := "http://" + addr; isAtlas(url) {
		return nil, url, nil
	}
	if explicit {
		return nil, "", i18n.Errorf("serve.port_busy", port, err)
	}
	ln, err = net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		return nil, "", fmt.Errorf("listen: %w", err)
	}
	return ln, "", nil
}

func isAtlas(url string) bool {
	client := &http.Client{Timeout: 2 * time.Second}
	resp, err := client.Get(url + "/v1/version")
	if err != nil {
		return false
	}
	defer resp.Body.Close()
	var body struct {
		Name string `json:"name"`
	}
	return json.NewDecoder(resp.Body).Decode(&body) == nil && body.Name == "atlas"
}

func openBrowser(url string) {
	var cmd *exec.Cmd
	switch runtime.GOOS {
	case "darwin":
		cmd = exec.Command("open", url)
	case "windows":
		cmd = exec.Command("rundll32", "url.dll,FileProtocolHandler", url)
	default:
		cmd = exec.Command("xdg-open", url)
	}
	if err := cmd.Start(); err != nil {
		log.Print(i18n.T("serve.browser_failed", err, url))
		return
	}
	go func() { _ = cmd.Wait() }()
}
