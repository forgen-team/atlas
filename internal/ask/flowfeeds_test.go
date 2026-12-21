package ask

import (
	"fmt"
	"strings"
	"testing"
)

// A screen showing pushed data: its state module (store/ring.ts, imported by
// it and the channel only) is filled by the channel, which tells the
// realtime messages apart by tag (!== 'RING_CARD'); the back end sets that
// tag on the message it sends. A shared module (util.ts, imported by many)
// is not the screen's state, and the back end's own tag test is no sender.
func TestFeeds(t *testing.T) {
	d := openDB(t)
	run := func(q string, args ...any) {
		t.Helper()
		if _, err := d.ExecContext(ctx, q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	for _, s := range [][2]string{{"SRCF", "fe"}, {"SRCB", "be"}} {
		run(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES (?, ?, 'git', ?, '{}')`, s[0], ws, s[1])
		run(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES (?, ?, 'abc', '2026-01-02T00:00:00Z', '1', 'done')`, "SNAP"+s[0][3:], s[0])
	}
	files := []struct {
		id         int64
		snap, path string
		text       string
	}{
		{801, "SNAPF", "src/components/CallStack.vue", "<script setup>\nimport { useRing } from '../store/ring'\nimport { fmt } from '../util'\n</script>\n"},
		{802, "SNAPF", "src/store/ring.ts", "export const useRing = defineStore('ring', {})\n"},
		{803, "SNAPF", "src/composables/useChannel.ts", "import { useRing } from '../store/ring'\nexport function useChannel() {\n  const on = (msg) => {\n    if (msg.type !== 'RING_CARD') return\n    useRing().push(msg.payload)\n  }\n}\n"},
		{804, "SNAPF", "src/util.ts", "export const fmt = (x) => x\n"},
		{805, "SNAPF", "src/composables/useOther.ts", "import { fmt } from '../util'\nif (x === 'OTHER_TAG') {}\n"},
		{811, "SNAPB", "src/desk/ring.ts", "export const handler = async () => {\n  const message = { type: 'RING_CARD', payload }\n  await publish(message)\n}\n"},
		{812, "SNAPB", "src/desk/check.ts", "if (m.type === 'RING_CARD') {}\n"},
		{806, "SNAPF", "src/components/Card.vue", "<template><div /></template>\n"},
		{807, "SNAPF", "src/composables/useCard.ts", "import Card from '../components/Card.vue'\nif (m.type === 'CARD_TAG') {}\n"},
	}
	for _, f := range files {
		lang := "typescript"
		if strings.HasSuffix(f.path, ".vue") {
			lang = "vue" // a component is not where state lives
		}
		run(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, ?, 10, ?)`, f.id, f.snap, f.path, lang, fmt.Sprint("hf", f.id))
		run(`INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, fmt.Sprint("hf", f.id), f.text)
		run(`INSERT INTO code_fts (rowid, path, content) VALUES (?, ?, ?)`, f.id, f.path, f.text)
	}
	for _, e := range [][2]int64{{801, 802}, {803, 802}, {801, 804}, {805, 804}, {801, 806}, {807, 806}} {
		run(`INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, detail_json) VALUES ('g', ?, ?, 'import', 'static', '{}')`, e[0], e[1])
	}
	for i := range feedImporters {
		id := int64(900 + i)
		run(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'SNAPF', ?, 'typescript', 1, 'hf804')`, id, fmt.Sprintf("src/x%d.ts", i))
		run(`INSERT INTO edges (snapshot_group, from_file, to_file, kind, certainty, detail_json) VALUES ('g', ?, 804, 'import', 'static', '{}')`, id)
	}
	s := searcher{db: d, ws: ws, snapshots: []string{"SNAPF", "SNAPB"}}
	snaps := map[string]string{"fe": "SNAPF", "be": "SNAPB"}
	got, err := s.feeds(ctx, snaps, []*screen{{id: 801, snap: "SNAPF", path: "src/components/CallStack.vue"}})
	if err != nil {
		t.Fatal(err)
	}
	var places []string
	for _, p := range got {
		places = append(places, fmt.Sprintf("%s:%s:%d<%s", p.Source, p.Path, p.Line, p.Via))
	}
	want := []string{"fe:src/composables/useChannel.ts:4<RING_CARD", "fe:src/store/ring.ts:0<state", "be:src/desk/ring.ts:2<RING_CARD"}
	if strings.Join(places, ",") != strings.Join(want, ",") {
		t.Errorf("feeds\n got %q\nwant %q", places, want)
	}
}
