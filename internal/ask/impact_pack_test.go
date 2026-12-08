package ask

import (
	"database/sql"
	"io/fs"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"testing/fstest"

	"github.com/forgen-team/atlas/internal/connector/git"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/snapshot"
	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// A made-up clinic desk: the desk API takes patients in at the reception and
// from a tablet check-in, searches them and keeps them in the patients table
// (with a migration and a request type); a separate billing service reads the
// same table through its own copy of the schema (and has a notice type named
// after patients that nothing writing them uses).
var deskFiles = fstest.MapFS{
	"package.json":     {Data: []byte(`{"name": "desk-api", "dependencies": {"express": "^4", "drizzle-orm": "^0.30"}}`)},
	"src/db/client.ts": {Data: []byte("export const db: any = {}\n")},
	"src/db/schema.ts": {Data: []byte(`import { pgTable, serial, text, integer } from 'drizzle-orm/pg-core'

export const patients = pgTable('patients', {
  id: serial('id').primaryKey(),
  name: text('name'),
  phone: text('phone'),
  birthDate: text('birth_date'),
})

export const receptions = pgTable('receptions', {
  id: serial('id').primaryKey(),
  patientId: integer('patient_id'),
  doctorId: integer('doctor_id'),
  visitedAt: text('visited_at'),
})
`)},
	"src/types/patient.ts": {Data: []byte(`export interface PatientBody {
  name: string
  phone: string
  birthDate: string
}
`)},
	"src/app.ts": {Data: []byte(`import express from 'express'
import reception from './routes/reception'
import tablet from './routes/tablet'

const app = express()
app.use(reception)
app.use(tablet)
export default app
`)},
	"src/routes/reception.ts": {Data: []byte(`import { Router } from 'express'
import { createReception } from '../services/reception.service'

const router = Router()

export async function receptionHandler(req: any, res: any) {
  const result = await createReception(req.body.patient, req.body.reception)
  res.json(result)
}

router.post('/receptions', receptionHandler)

export default router
`)},
	"src/services/reception.service.ts": {Data: []byte(`import { db } from '../db/client'
import { patients, receptions } from '../db/schema'
import type { PatientBody } from '../types/patient'

export async function createReception(patient: PatientBody, reception: { doctorId: number }) {
  const [row] = await db.insert(patients).values({ name: patient.name, phone: patient.phone, birthDate: patient.birthDate }).returning()
  await db.insert(receptions).values({ patientId: row.id, doctorId: reception.doctorId })
  return { patientId: row.id }
}
`)},
	"src/routes/tablet.ts": {Data: []byte(`import { Router } from 'express'
import { checkInFromTablet } from '../services/tablet-checkin'

const router = Router()

router.post('/tablet/check-in', async (req, res) => {
  res.json(await checkInFromTablet(req.body))
})

export default router
`)},
	"src/services/tablet-checkin.ts": {Data: []byte(`import { db } from '../db/client'
import { patients } from '../db/schema'

export async function checkInFromTablet(body: { name: string; phone: string }) {
  const found = await db.select().from(patients).where({ phone: body.phone })
  if (found.length > 0) {
    return found[0]
  }
  return db.insert(patients).values({ name: body.name, phone: body.phone })
}
`)},
	"src/services/patient-search.ts": {Data: []byte(`import { db } from '../db/client'
import { patients } from '../db/schema'

export async function searchPatients(keyword: string) {
  return db.select().from(patients).where({ name: keyword })
}
`)},
	"migrations/0001_patients.sql": {Data: []byte(`CREATE TABLE patients (
  id SERIAL PRIMARY KEY,
  name TEXT,
  phone TEXT,
  birth_date TEXT
);
`)},
}

var billingFiles = fstest.MapFS{
	"package.json":     {Data: []byte(`{"name": "billing-api", "dependencies": {"drizzle-orm": "^0.30"}}`)},
	"src/db/client.ts": {Data: []byte("export const db: any = {}\n")},
	"src/db/schema.ts": {Data: []byte(`import { pgTable, serial, text, integer } from 'drizzle-orm/pg-core'

export const patients = pgTable('patients', {
  id: serial('id').primaryKey(),
  name: text('name'),
  phone: text('phone'),
})

export const invoices = pgTable('invoices', {
  id: serial('id').primaryKey(),
  patientId: integer('patient_id'),
  total: integer('total'),
})
`)},
	"src/types/patient-notice.ts": {Data: []byte(`export interface PatientNotice {
  patientId: number
  message: string
}
`)},
	"src/invoice.ts": {Data: []byte(`import { db } from './db/client'
import { patients, invoices } from './db/schema'

export async function printInvoice(invoiceId: number) {
  const [inv] = await db.select().from(invoices).where({ id: invoiceId })
  const [who] = await db.select().from(patients).where({ id: inv.patientId })
  return { name: who.name, phone: who.phone, total: inv.total }
}
`)},
}

// reposWorkspace commits each file set as its own git repository (named by
// the map key), registers them all in one workspace and reads their code.
func reposWorkspace(t *testing.T, repos map[string]fs.FS) *sql.DB {
	t.Helper()
	if _, err := exec.LookPath("git"); err != nil {
		t.Skip("git is not installed")
	}
	st, err := store.Open(filepath.Join(t.TempDir(), "w.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	d := st.DB()
	root := t.TempDir()
	var snaps []string
	for _, name := range sortedKeys(repos) {
		repo := filepath.Join(root, name)
		if err := os.CopyFS(repo, repos[name]); err != nil {
			t.Fatal(err)
		}
		for _, args := range [][]string{{"init", "-q", "-b", "main"}, {"add", "-A"},
			{"-c", "user.name=t", "-c", "user.email=t@example.com", "commit", "-q", "-m", name}} {
			if out, err := exec.Command("git", append([]string{"-C", repo}, args...)...).CombinedOutput(); err != nil {
				t.Fatalf("git %v: %v\n%s", args, err, out)
			}
		}
		src, _, err := git.Register(ctx, d, ws, repo)
		if err != nil {
			t.Fatal(err)
		}
		snap, err := snapshot.Take(ctx, d, src.ID)
		if err != nil {
			t.Fatal(err)
		}
		snaps = append(snaps, snap.SnapshotID)
	}
	for _, id := range snaps {
		if _, err := extract.Run(ctx, d, id); err != nil {
			t.Fatal(err)
		}
	}
	return d
}

func deskWorkspace(t *testing.T) *sql.DB {
	return reposWorkspace(t, map[string]fs.FS{"desk-api": deskFiles, "billing-api": billingFiles})
}

// packPaths are the "path" or "path#symbol" places of a pack's code evidence.
func packPaths(p Pack) string {
	var out []string
	for _, it := range p.Items {
		l := it.Evidence.Locator
		_, sym, _ := strings.Cut(l.Symbol, "#")
		out = append(out, l.Path+"#"+sym)
	}
	return strings.Join(out, " ")
}

// "If I add a passport number at the reception, how far does it reach?" is
// not answered by the reception flow alone: the pack holds every place that
// keeps the same patient data — the tablet check-in that also writes it, the
// search that reads it, the migration, the request type and the billing
// service (another repository) that prints it.
func TestImpactQuestionPackReachesEveryUser(t *testing.T) {
	d := deskWorkspace(t)
	for _, q := range []string{
		"접수에서 여권번호 추가하면 어디까지 여파가 닿을까?",
		"If I add a passport number at reception, what else would it affect?",
	} {
		p, err := BuildPack(ctx, d, ws, q)
		if err != nil {
			t.Fatal(err)
		}
		got := packPaths(p)
		for _, want := range []string{
			"src/services/reception.service.ts", // the entry it starts from
			"src/services/tablet-checkin.ts",    // another entry writing patients
			"src/services/patient-search.ts",    // a reader
			"migrations/0001_patients.sql",      // the table's migration
			"src/types/patient.ts",              // the request type
			"src/invoice.ts#printInvoice",       // another repository reading it
		} {
			if !strings.Contains(got, want) {
				t.Errorf("%q: %s missing from the pack\n%s", q, want, packSummary(p, 30))
			}
		}
	}
}
