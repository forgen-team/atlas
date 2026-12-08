// Package impact is the change-impact analysis (DESIGN §2 step 5, §3 S6,
// §10 S17). From the changed code (files/symbols, a git branch or commit
// diff, or a pull request turned into such a diff) it walks the static graph
// backwards — who imports, calls or requests me over HTTP — and scores each
// reached node by depth and edge certainty (static > string_match >
// name_only). Around that deterministic graph it adds: other users of the
// same DB tables, files that often change together (history coupling, shown
// as "not visible statically"), related policy cards, test files, and the
// analysis limits (unseen) on the path. An optional L7 summary goes through
// egress.Client and keeps only sentences whose citations pass the local
// check (§6.4). Runs are stored in impact_runs.
package impact

// Input kinds.
const (
	KindSymbols = "symbols"
	KindDiff    = "diff"
	KindPR      = "pr"
)

// Input is what the user asked to analyse (impact_runs.input_json).
type Input struct {
	Kind string `json:"kind"`
	// symbols: targets "path#name", "path" (a whole file), optionally
	// prefixed "source:" (source name); or ids picked in the UI.
	Targets   []string `json:"targets,omitempty"`
	SymbolIDs []int64  `json:"symbolIds,omitempty"`
	FileIDs   []int64  `json:"fileIds,omitempty"`
	// diff: a git source (id or name) and two revisions; base...head
	// (changes on head since the merge base). pr: Source narrows the repo.
	Source string `json:"source,omitempty"`
	Base   string `json:"base,omitempty"`
	Head   string `json:"head,omitempty"`
	PR     int    `json:"pr,omitempty"`
	// Depth bounds the walk (0 = DefaultDepth).
	Depth int `json:"depth,omitempty"`
	// NoLLM skips the L7 summary even when a provider is on.
	NoLLM bool `json:"noLlm,omitempty"`
	// Prediction is what the user expected to break, written first.
	Prediction string `json:"prediction,omitempty"`
	// IncludeNoise keeps tests, generated files and doc repositories in the
	// main lists (default: they go to Hidden, see hideNoise).
	IncludeNoise bool `json:"includeNoise,omitempty"`
	// Couplings, when set, replaces the couplings table as the source of
	// "함께 바뀜" (the same thresholds apply). Only the self-check harness
	// sets it — to count co-change as of a pull request's merge, without the
	// PR itself and later commits. Not part of the API.
	Couplings CouplingLookup `json:"-"`
}

// CouplingLookup returns every file that changed together with subject
// ("<source id>:<path>"), as subject ids, with support and confidence.
type CouplingLookup func(subject string) ([]CouplingRow, error)

// CouplingRow is one co-changed file of a CouplingLookup.
type CouplingRow struct {
	Other      string
	Support    int
	Confidence float64
}

// Walk limits [추정 — 첫 실측 뒤 조정].
const (
	DefaultDepth = 2
	MaxDepth     = 6
	MaxNodes     = 800
)

// Graph is the deterministic result (impact_runs.graph_json).
type Graph struct {
	Seeds []Node `json:"seeds"`
	Nodes []Node `json:"nodes"` // reached nodes, by depth then score
	// More are reached nodes folded under "더 보기" by the trim rules
	// (common tables, read-only table neighbours, low scores) — kept, not dropped.
	More []Node `json:"more"`
	// Uses are what the changed code itself imports or calls (one hop
	// forward): not broken by the change, but often changed with it.
	Uses []Node `json:"uses"`
	// Related are files to look at with no direct link ("함께 볼 곳"):
	// siblings, co-dependents and test pairs, scored below every walked edge.
	Related []Node    `json:"related"`
	Coupled []Coupled `json:"coupled"`
	// Hidden are the noise files left out of Nodes, More, Uses and Related
	// (tests, generated files, excluded paths, doc repositories) — kept, the
	// screen shows them with "테스트·생성 파일 포함"; HiddenCoupled likewise.
	Hidden        []Node    `json:"hidden,omitempty"`
	HiddenCoupled []Coupled `json:"hiddenCoupled,omitempty"`
	NoiseIncluded bool      `json:"noiseIncluded,omitempty"`
	// Ranked are the result files to look at first, best first (at most RankedKept).
	Ranked   []Ranked `json:"ranked"`
	Policies []Policy `json:"policies"`
	Tests    Tests    `json:"tests"`
	// AskPeople are the top owners of the changed and reached files.
	AskPeople []AskPerson `json:"askPeople"`
	// ChangePeople own the changed code; AreaPeople the areas it reaches;
	// DeclaredOwners are what CODEOWNERS names for the changed files.
	ChangePeople   []AskPerson     `json:"changePeople"`
	AreaPeople     []AreaPeople    `json:"areaPeople"`
	DeclaredOwners []DeclaredOwner `json:"declaredOwners,omitempty"`
	Unseen         Unseen          `json:"unseen"`
	Notes          []string        `json:"notes"`
	Diff           *DiffInfo       `json:"diff,omitempty"`
	// Truncated: the walk hit MaxNodes and left reached code out (the depth
	// limit and the side lists' own caps do not set it).
	Truncated bool `json:"truncated"`
	// Prediction compares what the user expected with the result.
	Prediction *PredictionDiff `json:"prediction,omitempty"`
	Stats      GraphStats      `json:"stats"`
	// churn: "<source id>:<path>" → commits that changed the file in the
	// coupling window (history metrics), read for the ranking only.
	churn map[string]int
}

// GraphStats counts the result for lists and the summary line.
type GraphStats struct {
	Seeds        int            `json:"seeds"`
	Nodes        int            `json:"nodes"`
	Folded       int            `json:"folded"`
	Files        int            `json:"files"`   // distinct files of Seeds and Nodes — the changed code included
	Sources      int            `json:"sources"` // repositories of Seeds and Nodes
	ByDepth      map[int]int    `json:"byDepth"`
	ByCertainty  map[string]int `json:"byCertainty"`
	Components   []string       `json:"components"`
	CrossSources int            `json:"crossSources"` // nodes in another source than their parent
}

// Node is a changed or reached file or symbol. ID is "f<files.id>" or
// "s<symbols.id>" — the L7 summary cites these.
type Node struct {
	ID         string  `json:"id"`
	FileID     int64   `json:"fileId"`
	SymbolID   int64   `json:"symbolId,omitempty"`
	Source     string  `json:"source"`
	SourceID   string  `json:"sourceId"`
	Path       string  `json:"path"`
	Symbol     string  `json:"symbol,omitempty"` // symbol_path
	SymbolKind string  `json:"symbolKind,omitempty"`
	Line       int     `json:"line,omitempty"`
	EndLine    int     `json:"endLine,omitempty"`
	SnapshotID string  `json:"snapshotId"`
	Component  string  `json:"component,omitempty"`
	Depth      int     `json:"depth"`
	Score      float64 `json:"score"`
	Test       bool    `json:"test,omitempty"`
	Via        *Via    `json:"via,omitempty"` // how it was reached (nil for seeds)
}

// Via is the edge that reached a node: Node --kind--> From.
type Via struct {
	From      string `json:"from"`
	Kind      string `json:"kind"`      // import, submodule, call_resolved, call_name_only, http, db, db_shared
	Certainty string `json:"certainty"` // static, scip, string_match, name_only
	Line      int    `json:"line,omitempty"`
	Detail    string `json:"detail,omitempty"` // URL ↔ route pattern, table name, import spec
	Cross     bool   `json:"cross,omitempty"`  // crosses into another source (submodule, http)
}

// Coupled is a file that often changed together with a changed file.
type Coupled struct {
	Source     string  `json:"source"`
	SourceID   string  `json:"sourceId,omitempty"`
	Path       string  `json:"path"`
	With       string  `json:"with"` // the changed file
	Support    int     `json:"support"`
	Confidence float64 `json:"confidence"`
	StaticAlso bool    `json:"staticAlso"` // also reached statically
	FileID     int64   `json:"fileId,omitempty"`
	Window     string  `json:"window"`
}

// Policy is a policy card linked to a changed or reached symbol.
type Policy struct {
	CardID string `json:"cardId"`
	Title  string `json:"title"`
	Status string `json:"status"`
	Grade  string `json:"grade"`
	Node   string `json:"node"` // the node it is linked to
	Method string `json:"method"`
}

// Tests lists the test files among the reached nodes and the changed
// symbols no test reaches.
type Tests struct {
	Files    []Node   `json:"files"`
	Untested []string `json:"untested"` // seed node ids
}

// Unseen is the analysis limits in the changed and reached files.
type Unseen struct {
	Counts map[string]int `json:"counts"`
	Items  []UnseenItem   `json:"items"`
	// Always lists what static analysis can never see (DB triggers, queues …).
	Always []string `json:"always"`
}

// UnseenItem is one unseen row on the path.
type UnseenItem struct {
	Kind   string `json:"kind"`
	Source string `json:"source"`
	Path   string `json:"path"`
	Line   int    `json:"line,omitempty"`
	Note   string `json:"note,omitempty"`
	Node   string `json:"node"`
}

// DiffInfo describes a diff input after resolution.
type DiffInfo struct {
	Source    string     `json:"source"`
	Base      string     `json:"base"`
	Head      string     `json:"head"`
	MergeBase string     `json:"mergeBase,omitempty"`
	Files     []DiffFile `json:"files"`
	PR        *PRInfo    `json:"pr,omitempty"`
}

// DiffFile is one changed path with its changed line ranges (head side).
type DiffFile struct {
	Path    string   `json:"path"`
	Status  string   `json:"status"` // A, M, D, R…
	Ranges  [][2]int `json:"ranges,omitempty"`
	InIndex bool     `json:"inIndex"` // found in the latest snapshot
}

// PRInfo is the pull request a pr input resolved to.
type PRInfo struct {
	Repo        string `json:"repo"`
	Number      int    `json:"number"`
	Title       string `json:"title"`
	State       string `json:"state"`
	SourceRef   string `json:"sourceBranch"`
	DestRef     string `json:"destinationBranch"`
	MergeCommit string `json:"mergeCommit,omitempty"`
	URL         string `json:"url,omitempty"`
}
