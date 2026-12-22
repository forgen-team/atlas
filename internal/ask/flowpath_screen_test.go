package ask

import (
	"context"
	"path/filepath"
	"testing"

	"github.com/forgen-team/atlas/internal/store"
	wsmigrations "github.com/forgen-team/atlas/migrations/workspace"
)

// 체인의 첫 단계(caller)가 화면 파일이면, 그 단계의 줄은 요청 훅 줄이 아니라
// 사람이 누르는 곳 — 훅에서 꺼낸 이름을 부르는 핸들러 줄 — 이고, 단계 함수는 그 핸들러다.
func TestFlowPathCallerScreenPressesHandler(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	card := `<script setup lang="ts">
const {
  isConfirmOpen,
  onShowOrderCancelConfirm,
  onCancelOrder,
} = useOrderActions({
  onDone: () => {},
})

function remove() {
  onShowOrderCancelConfirm({ id: props.id })
}
</script>
<template>
  <Button @click="remove" />
  <CancelDialog @confirm="onCancelOrder" v-model:open="isConfirmOpen" />
</template>`
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'fe', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done')`)
	exec(`INSERT INTO file_blobs (content_hash, content) VALUES ('h1', ?)`, card)
	exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (1, 'N', 'src/Card.vue', 'vue', 17, 'h1')`)
	exec(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (1, 1, 'component', 'Card', 'src/Card.vue#Card', 1, 17, 'x')`)
	exec(`INSERT INTO symbols (id, file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (2, 1, 'function', 'remove', 'src/Card.vue#remove', 10, 12, 'y')`)

	s := searcher{db: db}
	pf := &PackFlow{Steps: []FlowStep{{ID: "s0", Kind: "screen", Label: "Card.vue", Sub: "src/Card.vue:6", Source: "fe", Caller: true}}}
	path, err := s.flowPath(ctx, map[string]string{"fe": "N"}, pf, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(path) != 1 {
		t.Fatalf("path = %s", mustJSON(t, path))
	}
	p := path[0]
	if p.Layer != "screen" || p.Kind != "press" || p.Loc.Line != 11 || p.Func != "remove" || p.Code != "onShowOrderCancelConfirm({ id: props.id })" {
		t.Errorf("screen step = %s", mustJSON(t, p))
	}
}

// 꺼낸 이름을 이 화면에서 부르지도 이벤트로 잇지도 않으면(다른 컴포넌트를 거쳐 요청이 간다),
// 사용자 이벤트에 걸린 이 화면 함수 중 체인 이름과 낱말이 겹치는 함수.
func TestPressLineEventHandlerFallback(t *testing.T) {
	lines := src(`
const { onCancelOrder, isPending } = useOrderActions()
function edit() {
  emit('edit')
}
export function cancelRow(id) {
  open.value = true
}
const reload = () => refetch()
</script>
<template>
  <Button @click="edit" />
  <Button @click="cancelRow(row.id)" />
  <Button onClick={reload} />
  <CancelDialog :on-confirm="onCancelOrder" :loading="isPending" />
</template>`)
	if got := pressLine(lines, 1, []string{"PATCH /orders/:id/cancel", "OrderService.cancel"}); got != 5 {
		t.Errorf("pressLine(event handler) = %d, want 5", got)
	}
	// 낱말이 겹치는 함수가 없으면 훅 줄
	if got := pressLine(lines, 1, []string{"GET /reports"}); got != 1 {
		t.Errorf("pressLine(no shared word) = %d, want 1", got)
	}
}

// 화면의 훅 함수가 확인 창 이벤트에 걸려 있으면 누르는 곳 다음에 확인 창이 그 이벤트를 보내는 줄이 단계로 온다.
// 서버 함수의 가드는 피호출 함수가 막을 때의 문구를, 조건·저장·보냄이 없는 함수는 빠지고 전체 수(PathTotal)로 남는다.
func TestFlowPathConfirmDialogGuardAndTotal(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	file := func(id int, snap, path, content string, syms ...any) {
		exec(`INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, path, content)
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, ?, ?, 'ts', 40, ?)`, id, snap, path, path)
		for k := 0; k+2 < len(syms); k += 3 {
			name := syms[k].(string)
			exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (?, 'function', ?, ?, ?, ?, 'x')`, id, name, path+"#"+name, syms[k+1], syms[k+2])
		}
	}
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('S', 'W', 'git', 'fe', '{}'), ('B', 'W', 'git', 'be', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('N', 'S', 'abc', '2026-01-02', '1', 'done'), ('M', 'B', 'def', '2026-01-02', '1', 'done')`)
	file(1, "N", "src/views/Card.vue", `<script setup lang="ts">
import CancelDialog from '@/views/orders/CancelDialog.vue'
const { onShowCancel, onCancelOrder } = useOrderActions()
function remove() {
  onShowCancel()
}
</script>
<template>
  <Button @click="remove" />
  <CancelDialog
    @on-cancel-order="onCancelOrder" />
</template>`, "remove", 4, 6)
	file(2, "N", "src/views/orders/CancelDialog.vue", `<script setup lang="ts">
const emit = defineEmits<{ (e: 'onCancelOrder'): void }>()
function onConfirm() {
  emit('onCancelOrder')
}
</script>`, "onConfirm", 3, 5)
	file(3, "N", "src/other/CancelDialog.vue", `<script setup lang="ts"></script>`)
	file(4, "M", "src/services/orders.ts", `export async function cancelOrder(id) {
  await assertOwner(id)
  return formatOrder(id)
}
export function formatOrder(id) {
  return String(id)
}`, "cancelOrder", 1, 4, "formatOrder", 5, 7)
	file(5, "M", "src/lib/guards.ts", `export async function assertOwner(id) {
  if (!id) {
    throw new ForbiddenError({ message: '본인 주문만 취소할 수 있습니다' })
  }
}`, "assertOwner", 1, 5)

	s := searcher{db: db}
	pf := &PackFlow{Steps: []FlowStep{
		{ID: "s0", Kind: "screen", Label: "Card.vue", Sub: "src/views/Card.vue:3", Source: "fe", Caller: true},
		{ID: "f1", Kind: "function", Label: "OrderService.cancelOrder", Sub: "src/services/orders.ts:1", Source: "be"},
		{ID: "f2", Kind: "function", Label: "formatOrder", Sub: "src/services/orders.ts:5", Source: "be", Parent: "f1"},
	}}
	path, err := s.flowPath(ctx, map[string]string{"fe": "N", "be": "M"}, pf, nil, nil, nil)
	if err != nil {
		t.Fatal(err)
	}
	if len(path) != 3 {
		t.Fatalf("path = %s", mustJSON(t, path))
	}
	if p := path[0]; p.Kind != "press" || p.Loc.Line != 5 || p.Func != "remove" {
		t.Errorf("screen = %s", mustJSON(t, p))
	}
	if p := path[1]; p.Kind != "press" || p.Layer != "screen" || p.Loc.Path != "src/views/orders/CancelDialog.vue" || p.Loc.Line != 4 || p.Func != "onConfirm" || p.Code != "emit('onCancelOrder')" {
		t.Errorf("dialog = %s", mustJSON(t, p))
	}
	if p := path[2]; p.Title != "OrderService.cancelOrder" || len(p.Conds) != 1 || p.Conds[0].Kind != "guard" || p.Conds[0].Message != "본인 주문만 취소할 수 있습니다" {
		t.Errorf("service = %s", mustJSON(t, p))
	}
	if pf.PathTotal != 4 || len(pf.PathOmitted) != 1 || pf.PathOmitted[0].Loc.Line == 0 {
		t.Errorf("PathTotal = %d, omitted = %s", pf.PathTotal, mustJSON(t, pf.PathOmitted))
	}
}

// 선언형 가드(설정 객체의 값으로 둔 권한 요구)는 피호출 함수가 거부하지 않는다 —
// 같은 스냅샷에서 그 설정 키를 읽는 코드(.required) 아래 첫 거부 문구가 결과다.
func TestGuardResultsDeclaredGuard(t *testing.T) {
	ctx := context.Background()
	st, err := store.Open(filepath.Join(t.TempDir(), "ws.db"))
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = st.Close() })
	if err := st.Migrate(ctx, wsmigrations.Files); err != nil {
		t.Fatal(err)
	}
	db := st.DB()
	exec := func(q string, args ...any) {
		t.Helper()
		if _, err := db.Exec(q, args...); err != nil {
			t.Fatalf("%s: %v", q, err)
		}
	}
	exec(`INSERT INTO sources (id, workspace_id, kind, name, config_json) VALUES ('B', 'W', 'git', 'be', '{}')`)
	exec(`INSERT INTO snapshots (id, source_id, commit_sha, taken_at, analyzer_version, status) VALUES ('M', 'B', 'def', '2026-01-02', '1', 'done')`)
	add := func(id int, path, content string) {
		exec(`INSERT INTO file_blobs (content_hash, content) VALUES (?, ?)`, path, content)
		exec(`INSERT INTO files (id, snapshot_id, path, lang, lines, content_hash) VALUES (?, 'M', ?, 'ts', 30, ?)`, id, path, path)
	}
	add(1, "src/routes/orders.ts", `export default async (app) => {
  app.delete(
    '/:id',
    {
      config: {
        required: requireAll(
          requireRole('order', 'delete'),
        ),
      },
    },
    handler,
  )
}`)
	add(2, "src/lib/roles.ts", `export const requireRole = (code, action) => ({ code, action })`)
	add(3, "src/lib/authz.ts", `const guard = async (req, reply) => {
  const need = req.routeOptions.config?.required
  if (!need) return
  if (!(await allowed(req, need))) {
    throw new Error('권한이 없습니다.')
  }
}`)
	exec(`INSERT INTO symbols (file_id, kind, name, symbol_path, start_line, end_line, span_hash) VALUES (2, 'function', 'requireRole', 'src/lib/roles.ts#requireRole', 1, 1, 'x')`)

	path := []PathStep{{Layer: "route", Loc: PathLoc{Source: "be", Path: "src/routes/orders.ts", Line: 2},
		Conds: []PathCond{{Kind: "guard", Then: PathLine{Line: 7, Code: "requireRole('order', 'delete'),"}}}}}
	if err := (searcher{db: db}).guardResults(ctx, map[string]string{"be": "M"}, path); err != nil {
		t.Fatal(err)
	}
	if got := path[0].Conds[0].Message; got != "권한이 없습니다." {
		t.Errorf("guard message = %q", got)
	}
	if got := enclosingKey(src(`config: {
  required: requireAll(
    requireRole('a'),
  ),
}`), 3); got != "required" {
		t.Errorf("enclosingKey = %q", got)
	}
}
