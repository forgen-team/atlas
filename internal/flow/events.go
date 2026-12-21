package flow

import (
	"context"
	"database/sql"
	"fmt"
	"regexp"
	"slices"
	"strings"

	"gopkg.in/yaml.v3"
)

// An event hand-off breaks the call graph like a queue does: a function
// publishes an event with a detail type on an event bus, and the platform
// runs whatever a deploy file subscribes to that detail type. The deploy
// file says it in one of two ways: a function whose events list an
// eventBridge pattern naming the detail type, or an event rule naming it
// whose target is a queue a function reads. The publisher names the detail
// type as a string literal next to its call (detailType: 'x', DetailType:
// "x", 'detail-type': 'x'). Matching the two names ties publisher to
// receiver, across repositories.

// eventHandoffs are the detail types the code publishes and the deploy files
// subscribe to.
type eventHandoffs struct {
	receivers map[string][]int64 // detail type → handler files receiving it
	senders   map[string][]int64 // detail type → functions publishing it
	sends     map[int64][]string // function → detail types it publishes
	receives  map[int64][]string // handler file → detail types it receives
}

// detailTypeLit is a detail type named as a string literal.
var detailTypeLit = regexp.MustCompile(`(?i)detail[-_]?type['"]?\s*[:=]\s*['"]([\w.:-]+)['"]`)

// handlerPath is a handler value: './src/x/y.handler' → src/x/y.
var handlerPath = regexp.MustCompile(`^\.?/?([\w@./-]+?)\.(\w+)$`)

func (ix *index) eventHandoffs(ctx context.Context, db *sql.DB) (*eventHandoffs, error) {
	ix.eventsOnce.Do(func() {
		ix.events, ix.eventsErr = ix.readEvents(ctx, db)
	})
	return ix.events, ix.eventsErr
}

func (ix *index) readEvents(ctx context.Context, db *sql.DB) (*eventHandoffs, error) {
	ev := &eventHandoffs{receivers: map[string][]int64{}, senders: map[string][]int64{}, sends: map[int64][]string{}, receives: map[int64][]string{}}
	if err := ix.readEventReceivers(ctx, db, ev); err != nil {
		return nil, err
	}
	if len(ev.receivers) == 0 {
		return ev, nil
	}
	if err := ix.readEventSenders(ctx, db, ev); err != nil {
		return nil, err
	}
	return ev, nil
}

// deployFn is a function a deploy file declares: its handler file, the
// detail types its eventBridge patterns name, the queues it reads.
type deployFn struct {
	file   int64
	types  []string
	queues []string
}

func (ix *index) readEventReceivers(ctx context.Context, db *sql.DB, ev *eventHandoffs) error {
	rows, err := db.QueryContext(ctx, `SELECT s.source_id, b.content FROM files f JOIN snapshots s ON s.id = f.snapshot_id
		JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND f.lang = 'yaml' AND (b.content LIKE '%detail-type%' OR b.content LIKE '%handler%')
		ORDER BY f.id`)
	if err != nil {
		return fmt.Errorf("flow event declarations: %w", err)
	}
	defer rows.Close()
	stems := ix.stemFiles()
	fns := map[string][]deployFn{} // source → functions
	rules := map[string][]string{} // source + queue → detail types routed to it
	for rows.Next() {
		var src, text string
		if err := rows.Scan(&src, &text); err != nil {
			return err
		}
		var root yaml.Node
		if yaml.Unmarshal([]byte(text), &root) != nil {
			continue
		}
		walkYAML(&root, func(m *yaml.Node) {
			if fn, ok := deployFunction(m, src, stems); ok {
				fns[src] = append(fns[src], fn)
			}
			if types, queues := eventRule(m); len(types) > 0 {
				for _, q := range queues {
					rules[pathKey(src, q)] = append(rules[pathKey(src, q)], types...)
				}
			}
		})
	}
	if err := rows.Err(); err != nil {
		return err
	}
	srcs := make([]string, 0, len(fns))
	for src := range fns {
		srcs = append(srcs, src)
	}
	slices.Sort(srcs)
	for _, src := range srcs {
		for _, fn := range fns[src] {
			types := slices.Clone(fn.types)
			for _, q := range fn.queues {
				types = append(types, rules[pathKey(src, q)]...)
			}
			for _, t := range types {
				if !slices.Contains(ev.receivers[t], fn.file) {
					ev.receivers[t] = append(ev.receivers[t], fn.file)
					ev.receives[fn.file] = append(ev.receives[fn.file], t)
				}
			}
		}
	}
	return nil
}

// readEventSenders finds the functions publishing a detail type some deploy
// file subscribes to: the function or method declared nearest above the
// literal.
func (ix *index) readEventSenders(ctx context.Context, db *sql.DB, ev *eventHandoffs) error {
	rows, err := db.QueryContext(ctx, `SELECT f.id, b.content FROM files f
		JOIN file_blobs b ON b.content_hash = f.content_hash
		WHERE f.snapshot_id IN (`+latestExtracted+`) AND f.lang <> 'yaml' AND b.content LIKE '%detail%type%'
		ORDER BY f.id`)
	if err != nil {
		return fmt.Errorf("flow event publishers: %w", err)
	}
	defer rows.Close()
	for rows.Next() {
		var id int64
		var text string
		if err := rows.Scan(&id, &text); err != nil {
			return err
		}
		if ix.files[id] == nil {
			continue // noise (tests, fixtures)
		}
		for _, m := range detailTypeLit.FindAllStringSubmatchIndex(text, -1) {
			t := text[m[2]:m[3]]
			if len(ev.receivers[t]) == 0 {
				continue
			}
			line := strings.Count(text[:m[0]], "\n") + 1
			var best *symbol // the declaration nearest above: a constant (a schema, a name table) sends nothing
			for _, sid := range ix.fileSyms[id] {
				if s := ix.symbols[sid]; s.line <= line && (best == nil || s.line > best.line) {
					best = s
				}
			}
			if best == nil || best.kind != "function" && best.kind != "method" || slices.Contains(ev.sends[best.id], t) {
				continue
			}
			ev.sends[best.id] = append(ev.sends[best.id], t)
			ev.senders[t] = append(ev.senders[t], best.id)
		}
	}
	return rows.Err()
}

// walkYAML calls fn on every mapping node under n.
func walkYAML(n *yaml.Node, fn func(*yaml.Node)) {
	if n == nil {
		return
	}
	if n.Kind == yaml.MappingNode {
		fn(n)
	}
	for _, c := range n.Content {
		walkYAML(c, fn)
	}
}

// yamlGet is the value of a key of a mapping node (nil when absent).
func yamlGet(m *yaml.Node, key string) *yaml.Node {
	if m == nil || m.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(m.Content); i += 2 {
		if m.Content[i].Value == key {
			return m.Content[i+1]
		}
	}
	return nil
}

// yamlStrings are the scalars of a scalar or a sequence of scalars.
func yamlStrings(n *yaml.Node) []string {
	switch {
	case n == nil:
		return nil
	case n.Kind == yaml.ScalarNode && n.Value != "":
		return []string{n.Value}
	case n.Kind == yaml.SequenceNode:
		var out []string
		for _, c := range n.Content {
			if c.Kind == yaml.ScalarNode && c.Value != "" {
				out = append(out, c.Value)
			}
		}
		return out
	}
	return nil
}

// getAttQueue is the resource an Arn value points at: !GetAtt Q.Arn or
// Fn::GetAtt: [Q, Arn].
func getAttQueue(n *yaml.Node) string {
	if n == nil {
		return ""
	}
	if n.Kind == yaml.ScalarNode && n.Tag == "!GetAtt" {
		q, _, _ := strings.Cut(n.Value, ".")
		return q
	}
	if v := yamlStrings(yamlGet(n, "Fn::GetAtt")); len(v) > 0 {
		q, _, _ := strings.Cut(v[0], ".")
		return q
	}
	return ""
}

// deployFunction reads a mapping declaring a function: a handler and the
// events running it.
func deployFunction(m *yaml.Node, src string, stems map[string]int64) (deployFn, bool) {
	h, events := yamlGet(m, "handler"), yamlGet(m, "events")
	if h == nil || h.Kind != yaml.ScalarNode || events == nil || events.Kind != yaml.SequenceNode {
		return deployFn{}, false
	}
	p := handlerPath.FindStringSubmatch(strings.TrimSpace(h.Value))
	if p == nil {
		return deployFn{}, false
	}
	id, ok := stems[pathKey(src, p[1])]
	if !ok {
		return deployFn{}, false
	}
	fn := deployFn{file: id}
	for _, e := range events.Content {
		if eb := yamlGet(e, "eventBridge"); eb != nil {
			fn.types = append(fn.types, yamlStrings(yamlGet(yamlGet(eb, "pattern"), "detail-type"))...)
		}
		if q := yamlGet(e, "sqs"); q != nil {
			if name := getAttQueue(yamlGet(q, "arn")); name != "" {
				fn.queues = append(fn.queues, name)
			} else if name := getAttQueue(q); name != "" {
				fn.queues = append(fn.queues, name)
			}
		}
	}
	return fn, len(fn.types)+len(fn.queues) > 0
}

// eventRule reads a mapping declaring an event rule: the detail types its
// pattern names and the queues it targets.
func eventRule(m *yaml.Node) (types, queues []string) {
	if t := yamlGet(m, "Type"); t == nil || t.Value != "AWS::Events::Rule" {
		return nil, nil
	}
	props := yamlGet(m, "Properties")
	types = yamlStrings(yamlGet(yamlGet(props, "EventPattern"), "detail-type"))
	if targets := yamlGet(props, "Targets"); targets != nil {
		for _, t := range targets.Content {
			if q := getAttQueue(yamlGet(t, "Arn")); q != "" {
				queues = append(queues, q)
			}
		}
	}
	return types, queues
}

// eventSenders are the functions publishing the detail types a handler file
// receives, outside that file.
func (ev *eventHandoffs) eventSenders(ix *index, fileID int64) []int64 {
	var out []int64
	for _, t := range ev.receives[fileID] {
		for _, s := range ev.senders[t] {
			if ix.symbols[s].fileID != fileID && !slices.Contains(out, s) {
				out = append(out, s)
			}
		}
	}
	return out
}

// EventLink is one event hand-off: a function in From publishes Type and the
// deploy files run the handler file To on it (file keys "<source>:<path>").
type EventLink struct {
	Type string `json:"type"`
	From string `json:"from"`
	To   string `json:"to"`
}

// EventLinks lists the workspace's event hand-offs, one per publishing file,
// receiving file and detail type.
func EventLinks(ctx context.Context, db *sql.DB) ([]EventLink, error) {
	ix, err := load(ctx, db)
	if err != nil {
		return nil, err
	}
	ev, err := ix.eventHandoffs(ctx, db)
	if err != nil {
		return nil, err
	}
	var out []EventLink
	seen := map[EventLink]bool{}
	for _, t := range sortedKeys(ev.senders) {
		for _, s := range ev.senders[t] {
			sym := ix.symbols[s]
			if sym == nil {
				continue
			}
			from := ix.fileKey(ix.files[sym.fileID])
			for _, r := range ev.receivers[t] {
				l := EventLink{Type: t, From: from, To: ix.fileKey(ix.files[r])}
				if !seen[l] {
					seen[l] = true
					out = append(out, l)
				}
			}
		}
	}
	return out, nil
}
