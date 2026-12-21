package impact

import (
	"math"
	"path"
	"regexp"
	"sort"
	"strings"

	"github.com/forgen-team/atlas/internal/filerole"
	"github.com/forgen-team/atlas/internal/snapshot"
)

// Ranked is one file of the result in the order a person should look at it
// ("먼저 볼 파일"). The walk, uses, look-together and co-changed lists each
// say *why* a file is there; the rank says *which first*. Every piece of
// evidence a file has adds its weight to one log-odds score (rankWeights),
// and Score is that score as a 0..1 likelihood that the file changes with
// the change. Reasons list the evidence kinds, strongest kind first.
type Ranked struct {
	Source   string   `json:"source"`
	SourceID string   `json:"sourceId"`
	Path     string   `json:"path"`
	FileID   int64    `json:"fileId,omitempty"`
	Score    float64  `json:"score"`
	Reasons  []string `json:"reasons"` // node | use | coupled | related:<kind>
}

// RankedKept is how many ranked files a result keeps.
const RankedKept = 50

// rankWeights are the log-odds weights of each piece of evidence [실측 —
// fitted on the tuning half of a workspace's merged PRs and confirmed on the
// checking half, co-change counted only from commits before each PR, DESIGN
// §12.1]. Kept round on purpose: the order matters, not the second digit.
var rankWeights = struct {
	Base float64
	// Reached by the walk: directly (depth 1) by a static import or call,
	// an HTTP call matched by string, a call matched by name only, or a
	// shared DB table; Indirect is depth 2 or more only (callers of callers —
	// the fan-out that floods a result). Field: names a column the change
	// is about (columns.go) [추정 — a static link's weight].
	Static, HTTP, NameOnly, SharedTable, Indirect, Field float64
	// PerNode is per ln(1 + nodes of the file in the walk).
	PerNode float64
	// What the changed code itself imports, calls or queries.
	UseImport, UseCall, UseDB float64
	// Look-together rules.
	Related map[string]float64
	// Co-change: Coupled + CoupledConf × confidence + CoupledSupport × ln(1 + support).
	Coupled, CoupledConf, CoupledSupport float64
	// A test file, and a test the walk reached (Tests.Files).
	Test, TestReached float64
	// Same folder share (0..1, nearness), one or two folders away, shared
	// name words (Jaccard 0..1, and any shared word).
	Near, OneFolder, TwoFolders, NameShare, NameAny float64
	// History activity: per ln(1 + commits that changed the file in a year).
	Churn float64
	// Not program code (docs, config, assets), another repository.
	NotCode, OtherSource float64
}{
	Base:   -4.5,
	Static: 0.9, HTTP: 0.6, NameOnly: 0.3, SharedTable: -0.3, Indirect: -1.0, Field: 0.9,
	PerNode:   0.5,
	UseImport: 1.0, UseCall: 0.6, UseDB: 1.8,
	Related: map[string]float64{relSibling: -0.9, relCoDep: -0.4, relTest: 0},
	Coupled: 0.1, CoupledConf: 0.4, CoupledSupport: 0.4,
	Test: 1.0, TestReached: -0.2,
	Near: 2.0, OneFolder: 0.3, TwoFolders: 0.2, NameShare: 1.5, NameAny: 0.5,
	Churn:   0.4,
	NotCode: -1.3, OtherSource: -0.3,
}

// reasonOrder is the evidence order of Ranked.Reasons: what the static
// graph proves, then history, then the look-together guesses.
var reasonOrder = map[string]int{"node": 0, "use": 1, "coupled": 2, "related:" + relTest: 3, "related:" + relSibling: 4, "related:" + relCoDep: 5}

// rankFile gathers the evidence of one file.
type rankFile struct {
	r                                               Ranked
	static, http, nameOnly, sharedTable, direct     bool
	field                                           bool
	nodes                                           int
	useImport, useCall, useDB, testReached, coupled bool
	related                                         string
	support                                         int
	conf                                            float64
}

// Rank orders the files of g (seed files left out): the walked nodes, the
// tests the walk reached, uses, look-together and co-changed files.
func Rank(g Graph) []Ranked {
	seedFiles := map[string]bool{}
	for _, n := range g.Seeds {
		seedFiles[n.SourceID+":"+n.Path] = true
	}
	byKey := map[string]*rankFile{}
	file := func(sourceID, source, p string, fileID int64, reason string) *rankFile {
		k := sourceID + ":" + p
		if seedFiles[k] {
			return nil
		}
		f := byKey[k]
		if f == nil {
			f = &rankFile{r: Ranked{Source: source, SourceID: sourceID, Path: p, FileID: fileID}}
			byKey[k] = f
		}
		if !contains(f.r.Reasons, reason) {
			f.r.Reasons = append(f.r.Reasons, reason)
		}
		return f
	}
	for _, n := range g.Nodes {
		if f := file(n.SourceID, n.Source, n.Path, n.FileID, "node"); f != nil {
			f.addNode(n)
		}
	}
	for _, n := range g.Tests.Files {
		if f := file(n.SourceID, n.Source, n.Path, n.FileID, "node"); f != nil {
			f.testReached = true
		}
	}
	for _, n := range g.Uses {
		if f := file(n.SourceID, n.Source, n.Path, n.FileID, "use"); f != nil && n.Via != nil {
			switch {
			case n.Via.Kind == "db":
				f.useDB = true
			case strings.HasPrefix(n.Via.Kind, "call"):
				f.useCall = true
			case n.Via.Kind == "import":
				f.useImport = true
			}
		}
	}
	for _, n := range g.Related {
		kind := ""
		if n.Via != nil {
			kind = n.Via.Kind
		}
		if f := file(n.SourceID, n.Source, n.Path, n.FileID, "related:"+kind); f != nil && f.related == "" {
			f.related = kind
		}
	}
	for _, c := range g.Coupled {
		if f := file(c.SourceID, c.Source, c.Path, c.FileID, "coupled"); f != nil && c.Support > f.support {
			f.coupled, f.support, f.conf = true, c.Support, c.Confidence
		}
	}
	out := make([]Ranked, 0, len(byKey))
	for _, f := range byKey {
		r := f.r
		r.Score = math.Round(sigmoid(f.logit(g))*10000) / 10000
		sort.SliceStable(r.Reasons, func(i, j int) bool { return reasonOrder[r.Reasons[i]] < reasonOrder[r.Reasons[j]] })
		out = append(out, r)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].Score != out[j].Score {
			return out[i].Score > out[j].Score
		}
		if out[i].Source != out[j].Source {
			return out[i].Source < out[j].Source
		}
		return out[i].Path < out[j].Path
	})
	return out
}

func (f *rankFile) addNode(n Node) {
	f.nodes++
	if n.Via == nil {
		return
	}
	if n.Depth > 1 {
		return
	}
	f.direct = true
	switch {
	case n.Via.Kind == "db_shared":
		f.sharedTable = true
	case n.Via.Kind == "field":
		f.field = true
	case n.Via.Kind == "http":
		f.http = true
	case n.Via.Certainty == "name_only" || n.Via.Certainty == CertaintyFileImport: // a link not sure to use the change
		f.nameOnly = true
	case n.Via.Certainty == "static" || n.Via.Certainty == "scip":
		f.static = true
	}
}

// logit adds up the evidence weights of the file.
func (f *rankFile) logit(g Graph) float64 {
	w := rankWeights
	s := w.Base
	add := func(on bool, v float64) {
		if on {
			s += v
		}
	}
	add(f.static, w.Static)
	add(f.http, w.HTTP)
	add(f.nameOnly, w.NameOnly)
	add(f.sharedTable, w.SharedTable)
	add(f.field, w.Field)
	add(f.nodes > 0 && !f.direct, w.Indirect)
	s += w.PerNode * math.Log1p(float64(f.nodes))
	add(f.useImport, w.UseImport)
	add(f.useCall, w.UseCall)
	add(f.useDB, w.UseDB)
	s += w.Related[f.related]
	if f.coupled {
		s += w.Coupled + w.CoupledConf*math.Min(1, f.conf) + w.CoupledSupport*math.Log1p(float64(f.support))
	}
	add(f.testReached, w.TestReached)
	return s + f.contextLogit(g)
}

// contextLogit weighs where the file is and how it lives: its role, how
// near and how alike it is to the changed files, and how often it changes.
func (f *rankFile) contextLogit(g Graph) float64 {
	w := rankWeights
	s := 0.0
	add := func(on bool, v float64) {
		if on {
			s += v
		}
	}
	p := f.r.Path
	add(filerole.IsTest(p), w.Test)
	add(!CodeLangs[snapshot.Lang(p)], w.NotCode)
	near, steps, same := 0.0, -1, false
	for _, sd := range g.Seeds {
		if sd.SourceID != f.r.SourceID {
			continue
		}
		same = true
		n, d := folderDistance(sd.Path, p)
		if n > near {
			near = n
		}
		if steps < 0 || d < steps {
			steps = d
		}
	}
	add(!same, w.OtherSource)
	s += w.Near * near
	add(steps == 1, w.OneFolder)
	add(steps == 2, w.TwoFolders)
	share := 0.0
	for _, sd := range g.Seeds {
		if sd.SourceID == f.r.SourceID {
			share = math.Max(share, nameShare(sd.Path, p))
		}
	}
	s += w.NameShare * share
	add(share > 0, w.NameAny)
	s += w.Churn * math.Log1p(float64(g.churn[f.r.SourceID+":"+p]))
	return s
}

func sigmoid(x float64) float64 { return 1 / (1 + math.Exp(-x)) }

// folderDistance is the share of folders two paths have in common (1 = same
// folder) and the folder steps between them (0 = same folder).
func folderDistance(a, b string) (float64, int) {
	da := strings.Split(a, "/")
	da = da[:len(da)-1]
	db := strings.Split(b, "/")
	db = db[:len(db)-1]
	common := 0
	for common < len(da) && common < len(db) && da[common] == db[common] {
		common++
	}
	return float64(common) / float64(max(len(da), len(db), 1)), len(da) + len(db) - 2*common
}

var (
	camelBreak = regexp.MustCompile(`([a-z0-9])([A-Z])`)
	nonWord    = regexp.MustCompile(`[^a-z0-9]+`)
	// nameStop are file-name words that say nothing about the subject.
	nameStop = map[string]bool{"index": true, "use": true, "get": true, "set": true, "the": true, "component": true, "vue": true, "test": true, "spec": true}
)

// nameWords are the words of a file name before its first dot
// ("useCustomerPicker.spec.ts" → customer, picker).
func nameWords(p string) map[string]bool {
	base, _, _ := strings.Cut(path.Base(p), ".")
	out := map[string]bool{}
	for _, t := range nonWord.Split(strings.ToLower(camelBreak.ReplaceAllString(base, "$1 $2")), -1) {
		if len(t) > 2 && !nameStop[t] {
			out[t] = true
		}
	}
	return out
}

// nameShare is the Jaccard share of the name words of two files.
func nameShare(a, b string) float64 {
	wa, wb := nameWords(a), nameWords(b)
	both := 0
	for t := range wa {
		if wb[t] {
			both++
		}
	}
	union := len(wa) + len(wb) - both
	if union == 0 {
		return 0
	}
	return float64(both) / float64(union)
}

func contains(list []string, s string) bool {
	for _, x := range list {
		if x == s {
			return true
		}
	}
	return false
}
