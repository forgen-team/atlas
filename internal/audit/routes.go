package audit

import (
	"context"
	"database/sql"
	"fmt"
	"math"
	"path"
	"regexp"
	"strings"

	"github.com/forgen-team/atlas/internal/extract/rulepack"
	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/i18n"
)

// routeRow compares one repository.
type routeRow struct {
	Source    string   `json:"source"`
	Scan      int      `json:"scan"`
	Extractor int      `json:"extractor"`
	DiffPct   *float64 `json:"diffPct"` // (extractor − scan) / scan × 100
}

// The plain text scan, independent of the extractor's syntax trees: common
// server framework spellings only, no project-specific names.
var (
	// Nest-style method decorators: @Get(), @Post('x') …
	reDecorator = regexp.MustCompile(`@(Get|Post|Put|Patch|Delete|All|Options|Head)\s*\(`)
	// Express / Koa router / Fastify / Hono: router.get('/x', …), instance.post<{ Body: B }>(`/x`, …)
	reMethodCall = regexp.MustCompile(`\b([A-Za-z_$][\w$]*)\s*\.\s*(get|post|put|patch|delete|del|all|options|head)\s*(?:<[^()]*>)?\s*\(\s*['"\x60]`)
	// fastify.route({ method: …, url: … })
	reRouteObject = regexp.MustCompile(`\.\s*route\s*\(\s*\{[^}]*\b(method|url)\s*:`)
	// Receivers that hold a server or router, not an HTTP client (axios, api, http);
	// "instance" is the usual name of a Fastify plugin's argument.
	reServerName = regexp.MustCompile(`(?i)(^|_)(router|app|server|fastify|instance|hono|routes?)$|Router$|App$|Server$`)
)

var scanExts = map[string]bool{".ts": true, ".mts": true, ".cts": true, ".js": true, ".mjs": true, ".cjs": true}

// countRoutes counts route declarations in one file's text.
func countRoutes(text string) int {
	n := len(reDecorator.FindAllStringIndex(text, -1)) + len(reRouteObject.FindAllStringIndex(text, -1))
	for _, m := range reMethodCall.FindAllStringSubmatch(text, -1) {
		if reServerName.MatchString(m[1]) {
			n++
		}
	}
	return n
}

// routeCount compares the extractor's server routes with the text scan per repository.
func routeCount(ctx context.Context, e *env) Metric {
	m := Metric{Key: MRoutes, Label: i18n.T("srv.audit.routes.label"), HigherIsBetter: false,
		Definition: i18n.T("srv.audit.routes.definition"),
		Condition:  i18n.T("srv.audit.routes.condition")}
	snaps, err := latestSnapshots(ctx, e.db)
	if err != nil {
		return failed(m, err)
	}
	var rows []routeRow
	diff, base := 0, 0
	for _, s := range snaps {
		scan, err := scanSnapshot(ctx, e.db, s.id)
		if err != nil {
			return failed(m, err)
		}
		ext, err := extractorRoutes(ctx, e.db, s.id)
		if err != nil {
			return failed(m, err)
		}
		if scan == 0 && ext == 0 {
			continue
		}
		r := routeRow{Source: s.source, Scan: scan, Extractor: ext}
		if scan > 0 {
			v := math.Round(float64(ext-scan)/float64(scan)*1000) / 10
			r.DiffPct = &v
		}
		rows = append(rows, r)
		diff += abs(ext - scan)
		base += scan
	}
	if len(rows) == 0 {
		return noData(m, i18n.T("srv.audit.routes.no_servers"))
	}
	if base == 0 {
		m = noData(m, i18n.T("srv.audit.routes.no_scan"))
		m.Sample = rows
		return m
	}
	m = okMetric(m, diff, base)
	m.Display = i18n.T("srv.audit.routes.display", pct(*m.Value), diff, base)
	m.Sample = rows
	return m
}

func abs(n int) int {
	if n < 0 {
		return -n
	}
	return n
}

func scanSnapshot(ctx context.Context, db *sql.DB, snapshotID string) (int, error) {
	rows, err := db.QueryContext(ctx, `SELECT f.path, b.content FROM files f JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id = ? AND f.excluded_reason IS NULL ORDER BY f.path`, snapshotID)
	if err != nil {
		return 0, fmt.Errorf("scan files: %w", err)
	}
	defer rows.Close()
	n := 0
	for rows.Next() {
		var p, text string
		if err := rows.Scan(&p, &text); err != nil {
			return 0, err
		}
		if !scanExts[strings.ToLower(path.Ext(p))] || strings.HasSuffix(p, ".d.ts") || filerole.IsTest(p) {
			continue
		}
		n += countRoutes(text)
	}
	return n, rows.Err()
}

func extractorRoutes(ctx context.Context, db *sql.DB, snapshotID string) (int, error) {
	var n int
	err := db.QueryRowContext(ctx, `SELECT COUNT(*) FROM routes r JOIN files f ON f.id = r.file_id
		WHERE f.snapshot_id = ? AND COALESCE(r.framework,'') NOT IN `+rulepack.ScreenFrameworksSQL(), snapshotID).Scan(&n)
	if err != nil {
		return 0, fmt.Errorf("extractor routes: %w", err)
	}
	return n, nil
}
