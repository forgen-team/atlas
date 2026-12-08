package extract_test

import (
	"context"
	"database/sql"
	"path/filepath"
	"strings"
	"testing"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// extractTestdata snapshots and extracts a testdata folder as one repository.
func extractTestdata(t *testing.T, dir string) *sql.DB {
	t.Helper()
	return extractFiles(t, testdataRepo(t, dir))
}

// extractFiles snapshots and extracts files (path → content) as one repository.
func extractFiles(t *testing.T, files map[string]string) *sql.DB {
	t.Helper()
	root := t.TempDir()
	repo := filepath.Join(root, "repo")
	newRepo(t, repo, files)
	gitRun(t, repo, "commit", "-q", "-m", "init")
	st, err := store.Open(filepath.Join(root, "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	ctx := context.Background()
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	src, _, err := git.Register(ctx, db, "ws", repo)
	if err != nil {
		t.Fatal(err)
	}
	snap, err := snapshot.Take(ctx, db, src.ID)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := extract.Run(ctx, db, snap.SnapshotID); err != nil {
		t.Fatal(err)
	}
	return db
}

// TestPrismaTypeORM extracts testdata/orm: a Prisma service (schema models,
// client calls) and a TypeORM service (entities, repositories, manager and
// active record calls). Column keys use the drizzle shape: pk, notNull, ref.
func TestPrismaTypeORM(t *testing.T) {
	db := extractTestdata(t, "testdata/orm")
	tables := query(t, db, `SELECT t.name, f.path, t.columns_json FROM db_tables t JOIN files f ON f.id = t.file_id`)
	want := []string{
		`customers | services/billing/prisma/schema.prisma | [{"name":"id","type":"Int","pk":true,"notNull":true},{"name":"email","type":"String","notNull":true},{"name":"name","type":"String"},{"name":"createdAt","type":"DateTime","dbName":"created_at","notNull":true}]`,
		`Invoice | services/billing/prisma/schema.prisma | [{"name":"id","type":"String","pk":true,"notNull":true},{"name":"customerId","type":"Int","dbName":"customer_id","notNull":true,"ref":{"table":"customers","column":"id"}},{"name":"status","type":"InvoiceStatus","notNull":true},{"name":"total","type":"Decimal","notNull":true}]`,
		`invoice_lines | services/billing/prisma/schema.prisma | [{"name":"invoiceId","type":"String","pk":true,"notNull":true,"ref":{"table":"Invoice","column":"id"}},{"name":"lineNo","type":"Int","pk":true,"notNull":true},{"name":"amount","type":"Decimal","notNull":true}]`,
		`users | services/orders/src/entities/user.entity.ts | [{"name":"id","type":"string","pk":true,"notNull":true},{"name":"displayName","type":"string","dbName":"display_name"},{"name":"email","type":"varchar","notNull":true},{"name":"createdAt","type":"Date","notNull":true}]`,
		`order_item | services/orders/src/entities/order.entity.ts | [{"name":"orderId","type":"number","pk":true,"notNull":true},{"name":"sku","type":"string","pk":true,"notNull":true},{"name":"quantity","type":"int","notNull":true}]`,
		`orders | services/orders/src/entities/order.entity.ts | [{"name":"id","type":"number","pk":true,"notNull":true},{"name":"userId","type":"string","dbName":"user_id","notNull":true,"ref":{"table":"users","column":"id"}},{"name":"note","type":"string"},{"name":"shipmentId","ref":{"table":"shipment","column":"id"}}]`,
		`shipment | services/orders/src/entities/shipment.entity.ts | [{"name":"id","type":"number","pk":true,"notNull":true},{"name":"carrier","type":"string","notNull":true}]`,
	}
	contains(t, "tables", tables, want...)
	if len(tables) != len(want) {
		t.Errorf("tables: %d, want %d", len(tables), len(want))
	}
	edges := query(t, db, `SELECT COALESCE(s.symbol_path, f.path), json_extract(e.detail_json, '$.table'), json_extract(e.detail_json, '$.via'),
		COALESCE(json_extract(e.detail_json, '$.op'), '-'), e.certainty
		FROM edges e JOIN files f ON f.id = e.from_file LEFT JOIN symbols s ON s.id = e.from_symbol WHERE e.kind = 'db'`)
	contains(t, "db edges", edges,
		"services/billing/src/invoices.ts#listInvoices | Invoice | model | select | string_match",
		"services/billing/src/invoices.ts#payInvoice | Invoice | model | update | string_match",
		"services/billing/src/invoices.ts#payInvoice | invoice_lines | model | delete | string_match",
		"services/billing/src/invoices.ts#CustomerService.register | customers | model | merge | string_match",
		"services/orders/src/orders.service.ts#OrdersService.findForUser | orders | entity | select | static",
		"services/orders/src/orders.service.ts#OrdersService.place | users | entity | select | static",
		"services/orders/src/orders.service.ts#OrdersService.place | orders | entity | merge | static",
		"services/orders/src/orders.service.ts#OrdersService.cancel | orders | entity | delete | static",
		"services/orders/src/orders.service.ts#OrdersService.ship | shipment | entity | insert | static",
		"services/orders/src/orders.service.ts#OrdersService.items | order_item | entity | select | static",
		"services/orders/src/orders.service.ts#OrdersService.countAll | orders | entity | select | static",
	)
	for _, e := range edges {
		for _, bad := range []string{"#User | orders", "#Order | users", "#Order | shipment", "OrdersService.cancel | orders | ident"} {
			if strings.Contains(e, bad) {
				t.Errorf("unexpected db edge %q", e)
			}
		}
	}
	syms := query(t, db, `SELECT s.kind, s.name, s.start_line, s.end_line FROM symbols s JOIN files f ON f.id = s.file_id WHERE f.path LIKE '%.prisma'`)
	contains(t, "prisma symbols", syms, "model | Customer | 16 | 24", "model | Invoice | 26 | 33", "model | InvoiceLine | 35 | 43")
}
