package narrate

import (
	"context"
	"database/sql"
	"errors"
	"fmt"
	"log"
	"slices"
	"strconv"
	"strings"
	"unicode/utf8"

	"github.com/forgen-team/atlas/internal/egress"
	"github.com/forgen-team/atlas/internal/extract"
	"github.com/forgen-team/atlas/internal/flow"
	"github.com/forgen-team/atlas/internal/graph/graphjob"
	"github.com/forgen-team/atlas/internal/jobs"
	"github.com/forgen-team/atlas/internal/llm"
	"github.com/forgen-team/atlas/internal/outlang"
	"github.com/forgen-team/atlas/internal/policy"
	"github.com/forgen-team/atlas/internal/secrets"
)

// 업무 묶음을 나눠 만들고 이어 붙인다. 기능이 많으면 한 번에 다 보내지 않고 ① 묶음 이름·한 줄만 먼저
// 정하고 ② 기능을 featureGroupsBatch 개씩 그 묶음에 배정한다. 수집 뒤 새로 생긴 기능은 묶음 정의를
// 그대로 둔 채 ②만 돌린다(사람이 고친 이름·옮긴 기능은 settings 에 있어 그대로 남는다). 한 묶음이
// 기능의 featureGroupSkew 를 넘게 가져가면 그 묶음만 모델에게 다시 쪼개게 한다.

const featureGroupsDefineSystem = `Speak only from the given feature list.
Each feature is one business function found in code: its name, the code area it lives in and one line.
Task: name {count} business groups the people who use the product would use to sort these features (e.g. {group_examples}).
- Merge small code areas into the nearest group; do not make a group per code area.
- The groups together must cover every feature; no group should hold most of them.
- name: {name_limit}, business words, no code tokens. line: {line_style}, what the group is for people.
{language}
Output: one object of the JSON schema below.
Schema: {"groups":[{"name":"…","line":"…"}]}`

const featureGroupsAssignSystem = `Speak only from the given groups and feature list.
Each feature is one business function found in code: its name, one line, the code area it lives in, the tables it writes and the screens that call it.
Task: put each feature (F1 …) into the one group (G1 …) it belongs to.
- Use only the given group ids and feature ids. Leave a feature out only when no group fits it at all.
- order: the group's features of this list in the order the work happens (e.g. {order_example}). Put a feature in order only when its place in the work is clear.
- other: the group's features whose place in the work order is not clear.
Output: one object of the JSON schema below.
Schema: {"groups":[{"id":"G1","order":["F3","F1"],"other":["F7"]}]}`

const featureGroupsSplitSystem = `Speak only from the given feature list.
These features were put into one business group, "{group}", that holds too many of the product's features to be useful.
Task: split them into {split_count} smaller business groups the people who use the product would name.
- Every feature id (F1 …) goes into exactly one group. Never use an id that is not in the input.
- name: {name_limit}, business words, no code tokens. line: {line_style}, what the group is for people.
- order: the group's features in the order the work happens (e.g. {order_example}), only when its place is clear; other: the rest.
{language}
Output: one object of the JSON schema below.
Schema: {"groups":[{"name":"…","line":"…","order":["F3","F1"],"other":["F7"]}]}`

const (
	featureGroupsSplitMin = 2
	featureGroupsSplitMax = 4
)

var featureGroupsSplitFrags = []string{"split_count", "2 to 4", "2~4개"}

type groupDefsOutput struct {
	Groups []struct {
		Name string `json:"name"`
		Line string `json:"line"`
	} `json:"groups"`
}

type groupAssignOutput struct {
	Groups []struct {
		ID    string   `json:"id"`
		Order []string `json:"order"`
		Other []string `json:"other"`
	} `json:"groups"`
}

// grouper sends the grouping calls of one run and keeps their call ids.
type grouper struct {
	client *egress.Client
	lang   outlang.Lang
	byID   map[string]flow.Feature
	calls  []string
}

// askJSON sends req, and once more with retry added when the answer is not
// JSON of T or ok says no; errSchema after that.
func askJSON[T any](ctx context.Context, g *grouper, req llm.Request, ok func(T) bool, retry string) (T, error) {
	user := req.User
	for attempt := 0; ; attempt++ {
		res, err := g.client.Complete(ctx, egress.Request{Request: req})
		if res.Call.ID != "" {
			g.calls = append(g.calls, res.Call.ID)
		}
		if err != nil {
			var zero T
			return zero, err
		}
		out, perr := llm.DecodeJSON[T](res.Text)
		if perr == nil && ok(out) {
			return out, nil
		}
		if attempt == 1 {
			var zero T
			return zero, errSchema
		}
		req.User = user + "\n\n" + retry
	}
}

func (g *grouper) fill(tmpl string, extra ...string) string {
	return g.lang.Fill(tmpl, append(append([]string{}, featureGroupsFrags...), extra...)...)
}

// define asks for the groups' names and lines only (every feature's name and area).
func (g *grouper) define(ctx context.Context, list []flow.Feature) (FeatureGroupsDraft, error) {
	var b strings.Builder
	b.WriteString("업무 기능 (id · 이름 · 코드 영역 · 한 줄):\n")
	for i, f := range list {
		fmt.Fprintf(&b, "F%d · %s · %s · %s\n", i+1, f.Name, areaOf(f), clipLine(f.Line, featureGroupLineRunes))
	}
	out, err := askJSON(ctx, g, llm.Request{Point: AreaDraftPoint, System: g.fill(featureGroupsDefineSystem), User: b.String(), JSON: true, MaxTokens: 4000},
		func(o groupDefsOutput) bool {
			return len(o.Groups) >= featureGroupsMin-2 && len(o.Groups) <= featureGroupsMax+2
		},
		"이전 출력이 스키마에 맞지 않았다(groups 가 6~10개가 아니거나 JSON 이 아님). 지시한 JSON 스키마의 객체 하나만 다시 출력하라.")
	if err != nil {
		return FeatureGroupsDraft{}, err
	}
	var d FeatureGroupsDraft
	for _, x := range out.Groups {
		name := strings.TrimSpace(x.Name)
		if name == "" || utf8.RuneCountInString(name) > featureGroupNameRunes*2 {
			continue
		}
		d.Groups = append(d.Groups, draftGroup{ID: fmt.Sprintf("g%d", len(d.Groups)+1), Name: name,
			Line: clipLine(strings.TrimSpace(x.Line), featureGroupLineRunes*2), Order: []string{}, Other: []string{}})
	}
	if len(d.Groups) == 0 {
		return d, errSchema
	}
	return d, nil
}

// assign hands features out to d's groups featureGroupsBatch at a time; the
// ones a batch's answer leaves out (or a batch whose answer fails the schema
// twice) go where placeLeftOut says. A provider error stops it.
func (g *grouper) assign(ctx context.Context, d *FeatureGroupsDraft, list []flow.Feature) error {
	targets := make([]int, 0, len(d.Groups)) // G1… → index in d.Groups
	var head strings.Builder
	head.WriteString("묶음 (id · 이름 · 한 줄):\n")
	for gi, x := range d.Groups {
		if x.ID == UnsortedGroupID {
			continue
		}
		targets = append(targets, gi)
		fmt.Fprintf(&head, "G%d · %s · %s\n", len(targets), x.Name, x.Line)
	}
	if len(targets) == 0 {
		placeLeftOut(d, list, g.byID, g.lang)
		return nil
	}
	in := map[string]bool{}
	for _, x := range d.Groups {
		for _, fid := range append(append([]string{}, x.Order...), x.Other...) {
			in[fid] = true
		}
	}
	for start := 0; start < len(list); start += featureGroupsBatch {
		batch := list[start:min(len(list), start+featureGroupsBatch)]
		var b strings.Builder
		b.WriteString(head.String())
		b.WriteString("\n" + featureListHead)
		refs := map[string]string{}
		for i, f := range batch {
			ref := fmt.Sprintf("F%d", i+1)
			refs[ref] = f.ID
			writeGroupFeature(&b, ref, f)
		}
		out, err := askJSON(ctx, g, llm.Request{Point: AreaDraftPoint, System: g.fill(featureGroupsAssignSystem), User: b.String(), JSON: true, MaxTokens: 6000},
			func(o groupAssignOutput) bool { return len(o.Groups) > 0 },
			"이전 출력이 스키마에 맞지 않았다. 지시한 JSON 스키마의 객체 하나만 다시 출력하라.")
		if err != nil && !errors.Is(err, errSchema) {
			return err
		}
		for _, x := range out.Groups {
			n, cerr := strconv.Atoi(strings.TrimPrefix(strings.TrimSpace(x.ID), "G"))
			if cerr != nil || n < 1 || n > len(targets) {
				continue
			}
			dg := &d.Groups[targets[n-1]]
			for _, part := range []struct {
				refs []string
				to   *[]string
			}{{x.Order, &dg.Order}, {x.Other, &dg.Other}} {
				for _, r := range part.refs {
					if fid, ok := refs[strings.TrimSpace(r)]; ok && !in[fid] {
						in[fid] = true
						*part.to = append(*part.to, fid)
					}
				}
			}
		}
		var left []flow.Feature
		for _, f := range batch {
			if !in[f.ID] {
				in[f.ID] = true
				left = append(left, f)
			}
		}
		placeLeftOut(d, left, g.byID, g.lang)
	}
	return nil
}

// splitSkewed asks the model to split each group holding more than
// featureGroupSkew of the features (counting only features still in byID). A
// group a person renamed and the unsorted group are kept. The first part keeps
// the group's id (people's moves into it stay valid); the others get new ids.
// An answer that fails the schema twice keeps the group as it is.
func (g *grouper) splitSkewed(ctx context.Context, d *FeatureGroupsDraft, e FeatureGroupEdits) error {
	size := func(x draftGroup) int {
		n := 0
		for _, fid := range append(append([]string{}, x.Order...), x.Other...) {
			if _, ok := g.byID[fid]; ok {
				n++
			}
		}
		return n
	}
	total := 0
	for _, x := range d.Groups {
		total += size(x)
	}
	if total < featureGroupSkewMin {
		return nil
	}
	for gi := 0; gi < len(d.Groups); gi++ {
		x := d.Groups[gi]
		if x.ID == UnsortedGroupID || float64(size(x)) <= featureGroupSkew*float64(total) {
			continue
		}
		if _, renamed := e.Names[x.ID]; renamed {
			continue
		}
		parts, err := g.split(ctx, x)
		if errors.Is(err, errSchema) {
			continue
		}
		if err != nil {
			return err
		}
		next := nextGroupNum(d)
		for i := range parts {
			if i == 0 {
				parts[i].ID = x.ID
			} else {
				parts[i].ID = fmt.Sprintf("g%d", next)
				next++
			}
		}
		d.Groups = slices.Concat(d.Groups[:gi], parts, d.Groups[gi+1:])
		gi += len(parts) - 1
	}
	return nil
}

func (g *grouper) split(ctx context.Context, x draftGroup) ([]draftGroup, error) {
	var b strings.Builder
	b.WriteString(featureListHead)
	refs := map[string]string{}
	var ids []string
	for _, fid := range append(append([]string{}, x.Order...), x.Other...) {
		f, ok := g.byID[fid]
		if !ok {
			continue
		}
		ref := fmt.Sprintf("F%d", len(ids)+1)
		refs[ref] = fid
		ids = append(ids, fid)
		writeGroupFeature(&b, ref, f)
	}
	out, err := askJSON(ctx, g, llm.Request{Point: AreaDraftPoint, System: g.fill(strings.ReplaceAll(featureGroupsSplitSystem, "{group}", x.Name), featureGroupsSplitFrags...),
		User: b.String(), JSON: true, MaxTokens: featureGroupsMaxTokens},
		func(o featureGroupsOutput) bool {
			return len(o.Groups) >= featureGroupsSplitMin && len(o.Groups) <= featureGroupsSplitMax
		},
		"이전 출력이 스키마에 맞지 않았다(groups 가 2~4개가 아니거나 JSON 이 아님). 지시한 JSON 스키마의 객체 하나만 다시 출력하라.")
	if err != nil {
		return nil, err
	}
	sub := make([]flow.Feature, 0, len(ids))
	for _, fid := range ids {
		sub = append(sub, g.byID[fid])
	}
	parts := groupsFromOutput(out, refs, sub, g.lang)
	if len(parts.Groups) < featureGroupsSplitMin {
		return nil, errSchema
	}
	// left out of the split: they were in this group, so they stay in its first part
	for i := 1; i < len(parts.Groups); i++ {
		if parts.Groups[i].ID == UnsortedGroupID {
			parts.Groups[0].Other = append(parts.Groups[0].Other, parts.Groups[i].Other...)
			parts.Groups = slices.Delete(parts.Groups, i, i+1)
			i--
		}
	}
	return parts.Groups, nil
}

func nextGroupNum(d *FeatureGroupsDraft) int {
	n := 0
	for _, x := range d.Groups {
		if v, err := strconv.Atoi(strings.TrimPrefix(x.ID, "g")); err == nil && v > n {
			n = v
		}
	}
	return n + 1
}

// FeatureAssignResult is what one incremental assignment did.
type FeatureAssignResult struct {
	Skipped string `json:"skipped,omitempty"` // AutoSkip* or "no-groups": nothing was sent
	New     int    `json:"new"`               // features in no group, not moved by a person
	Groups  int    `json:"groups"`
	Stopped string `json:"stopped,omitempty"` // provider refusal that ended the run
}

// AssignNewFeatures hands the features that are in no stored group (found
// after the grouping was made, not moved by a person) out to the stored
// groups, keeping their names and ids; a group that then holds most of the
// features is split. Nothing is sent when there are no groups yet or no new
// features. The stored input hash is kept ([AI로 업무 묶음 만들기] still remakes them all).
func AssignNewFeatures(ctx context.Context, db *sql.DB, client *egress.Client, list []flow.Feature) (FeatureAssignResult, error) {
	var res FeatureAssignResult
	d, hash, err := loadFeatureGroups(ctx, db)
	if err != nil {
		return res, err
	}
	if d == nil || len(d.Groups) == 0 {
		res.Skipped = "no-groups"
		return res, nil
	}
	e, err := LoadFeatureGroupEdits(ctx, db)
	if err != nil {
		return res, err
	}
	in := map[string]bool{}
	for _, x := range d.Groups {
		for _, fid := range append(append([]string{}, x.Order...), x.Other...) {
			in[fid] = true
		}
	}
	var fresh []flow.Feature
	for _, f := range list {
		if _, moved := e.Moves[f.ID]; !in[f.ID] && !moved {
			fresh = append(fresh, f)
		}
	}
	res.New, res.Groups = len(fresh), len(d.Groups)
	if len(fresh) == 0 {
		return res, nil
	}
	lang, err := outlang.Load(ctx, db)
	if err != nil {
		return res, err
	}
	s, err := egress.Load(ctx, db)
	if err != nil {
		return res, err
	}
	g := grouper{client: client, lang: lang, byID: featuresByID(list)}
	err = g.assign(ctx, d, fresh)
	if err == nil {
		err = g.splitSkewed(ctx, d, e)
	}
	if stopsRun(err) {
		res.Stopped = err.Error()
		return res, nil
	}
	if err != nil {
		return res, fmt.Errorf("feature groups: %w", err)
	}
	res.Groups = len(d.Groups)
	return res, saveFeatureGroups(ctx, db, hash, s.Model(AreaDraftPoint), g.calls, *d)
}

// FeatureGroupsJobKind is the jobs.kind of an incremental group assignment
// (after a collection, and at start for the features found since the last one).
const FeatureGroupsJobKind = "feature-groups-assign"

// FeatureGroupsJobInput is the input of a group assignment job.
type FeatureGroupsJobInput struct {
	WorkspaceID string `json:"workspaceId"`
}

// AutoAssignFeatures runs one incremental assignment over the workspace's
// features unless the model may not be called here (a copy, L10 off, no consent).
func AutoAssignFeatures(ctx context.Context, db *sql.DB, client *egress.Client) (FeatureAssignResult, error) {
	why, err := autoSkipAt(ctx, db, AreaDraftPoint)
	if err != nil || why != "" {
		return FeatureAssignResult{Skipped: why}, err
	}
	// names first: the groups read them, and a name the code gave many
	// features alike gets one of its own (an unchanged input is not sent again)
	if _, err := NameSharedFeaturesNow(ctx, db, client); err != nil {
		log.Printf("narrate: feature names: %v", err)
	}
	list, _, err := Features(ctx, db)
	if err != nil {
		return FeatureAssignResult{}, err
	}
	return AssignNewFeatures(ctx, db, client, list)
}

// FeatureGroupsJobHandler runs group assignment jobs (after the extract,
// graph, policy and journey jobs of the workspace: the features are current).
func FeatureGroupsJobHandler(store *secrets.Store) jobs.Handler {
	return func(ctx context.Context, db *sql.DB, job jobs.Job) (any, error) {
		res, err := AutoAssignFeatures(ctx, db, egress.New(db, store))
		if err == nil && res.Skipped == "" && res.New > 0 {
			log.Printf("narrate: %d new features of %s handed out to %d groups %s", res.New, job.WorkspaceID, res.Groups, res.Stopped)
		}
		return res, err
	}
}

// QueueFeatureGroups adds a feature names and group assignment job for the
// workspace when the model may be called (one queued job at a time); without
// groups the job only names.
func QueueFeatureGroups(ctx context.Context, db *sql.DB, workspaceID string) error {
	if workspaceID == "" {
		return nil
	}
	why, err := autoSkipAt(ctx, db, AreaDraftPoint)
	if err != nil || why != "" {
		return err
	}
	_, err = jobs.Queue(ctx, db, FeatureGroupsJobKind, workspaceID, FeatureGroupsJobInput{WorkspaceID: workspaceID})
	return err
}

func init() {
	jobs.Follow(FeatureGroupsJobKind, extract.JobKind, graphjob.Kind, policy.JobKind, JourneyJobKind)
	extract.OnDone(QueueFeatureGroups)
}
