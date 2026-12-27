import { useEffect, useLayoutEffect, useMemo, useRef, useState, type ReactNode } from "react";
import { useNavigate } from "react-router-dom";
import { Button } from "@forgen-team/ui";
import { EvidenceOpen } from "@/src/pages/knowledge/EvidenceView";
import { useStartImpact } from "@/src/pages/code/impact/api";
import { featureHref, featureOfRoute, featureOfTarget, useFeatures } from "@/src/pages/features/api";
import { useShownRunContext } from "@/src/pages/features/shownRun";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { REPORT_SUBHEAD_TEXT } from "@/src/shared/ui/ReportCard";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { useT, type MessageKey } from "@/src/shared/i18n";
import type { AnswerClaim, Pack, PackFlow, PackFlowStep } from "./api";

/**
 * 답의 동작 흐름도: 서버가 근거 묶음을 만들 때 찾은 호출 사슬(정적 분석, pack.flow)을 층별 가로 흐름으로 그린다.
 * 층은 화면 · API · 서비스 · DB·외부 4줄, 상자는 호출 순서대로 왼쪽에서 오른쪽으로 놓이고 화살표가 부모에서 자식으로 간다.
 * 저장소를 건너는 화살표는 굵은 강조색에 건너간 저장소 이름표를 단다. 표로 가는 화살표에는 읽기·쓰기 이름표.
 * 한 단계가 표를 TABLE_FOLD 개 넘게 쓰면 앞의 몇 개만 두고 "N개 더" 상자로 접는다(누르면 펼침).
 * 상자를 누르면 그 코드(정확한 줄)가 흐름도 아래에 펼쳐지고 [이걸 바꾸면?]으로 그 코드의 영향 분석을 바로 시작한다.
 * 사슬을 못 찾았으면 이 칸은 없다(인용 순서로 흉내 내지 않는다).
 */

type Verify = NonNullable<AnswerClaim["evidence"]>[number]["verify"];

type Lane = "screen" | "api" | "service" | "data";

const LANES: Lane[] = ["screen", "api", "service", "data"];

const LANE_LABEL: Record<Lane, MessageKey> = {
  screen: "ask.flow.lane.screen", api: "ask.flow.lane.api", service: "ask.flow.lane.service", data: "ask.flow.lane.data",
};

const KIND_LABEL: Record<PackFlowStep["kind"], MessageKey> = {
  screen: "ask.flow.kind.screen", file: "ask.flow.kind.file", function: "ask.flow.kind.function", http: "ask.flow.kind.http",
  route: "ask.flow.kind.route", handler: "ask.flow.kind.handler", table: "ask.flow.kind.table",
};

/** 한 단계 아래 표가 이보다 많으면 접는다. 접을 때는 앞의 TABLE_FOLD-1 개 + "N개 더". */
export const TABLE_FOLD = 4;

/** 흐름도의 상자: 사슬 단계이거나, 접힌 표들을 대신하는 "N개 더" 상자. */
type Step = PackFlowStep & { folded?: number };

/** 층 이름 — 쓰는 곳 표의 층 이름과 같은 낱말. 저장 층에 외부 호출(http)이 있으면 「저장·외부」. */
function laneLabel(lane: Lane, external: boolean): MessageKey {
  return lane === "data" && external ? "ask.flow.lane.data_ext" : LANE_LABEL[lane];
}

function laneOf(s: Step): Lane {
  if (s.caller || s.kind === "screen") { return "screen"; }
  if (s.kind === "route") { return "api"; }
  if (s.kind === "table" || s.kind === "http") { return "data"; }
  return "service";
}

function verbKey(s: Step): MessageKey | null {
  if (s.kind !== "table" || s.folded) { return null; }
  if (!s.op) { return "ask.flow.uses"; }
  return s.op === "select" ? "ask.flow.read" : "ask.flow.write";
}

function fileLabel(sub?: string): string {
  if (!sub) { return ""; }
  const line = sub.match(/:(\d+)/)?.[1];
  const file = sub.replace(/:\d.*$/, "");
  return `${file.slice(file.lastIndexOf("/") + 1)}${line ? `:${line}` : ""}`;
}

/**
 * 함수·처리기 이름 "주인.이름"(예: 클래스.메서드)을 [주인, 이름]으로 나눈다 — 상자가 좁으면 주인을 줄이고 이름은 남긴다.
 * 같은 주인의 두 메서드가 둘 다 "주인…"으로 잘려 구별되지 않던 것(감사 S3). 파일·API·표 이름은 나누지 않는다.
 */
export function memberParts(s: Pick<PackFlowStep, "kind" | "label">): [owner: string, name: string] {
  if (s.kind !== "function" && s.kind !== "handler") { return ["", s.label]; }
  const i = s.label.lastIndexOf(".");
  if (i <= 0 || i === s.label.length - 1) { return ["", s.label]; }
  return [s.label.slice(0, i), s.label.slice(i + 1)];
}

/** 이름이 두 줄로 넘어갈 때 낱말 경계(소문자→대문자, _ / . - 뒤)에서 접히게 <wbr> 을 끼운다(그래도 안 들어가면 그때만 글자 사이). */
function breakable(name: string): ReactNode[] {
  return name.split(/(?<=[a-z0-9])(?=[A-Z])|(?<=[_/.-])/).flatMap((part, i) => (i === 0 ? [part] : [<wbr key={i} />, part]));
}

/** 표가 TABLE_FOLD 개를 넘는 부모는 앞의 몇 개만 남기고 "N개 더" 상자 하나로 바꾼다(펼친 부모는 그대로). */
/**
 * 답에 나온 단계만: keep 이 참인 단계(답이 인용했거나 업무 이름이 붙은 단계)와 사슬의 머리(호출하는 화면·라우트),
 * 그 단계들 아래의 표만 남기고, 남은 단계의 부모는 가장 가까운 남은 조상으로 잇는다. 순서(pre-order)는 그대로.
 */
export function focusSteps(steps: PackFlowStep[], keep: (s: PackFlowStep) => boolean): PackFlowStep[] {
  const byId = new Map(steps.map((s) => [s.id, s]));
  const kept = new Set(steps.filter((s) => s.kind !== "table" && (s.caller || s.kind === "route" || keep(s))).map((s) => s.id));
  for (const s of steps) {
    if (s.kind === "table" && s.parent && kept.has(s.parent)) { kept.add(s.id); }
  }
  const up = (id?: string): string | undefined => {
    let p = id;
    while (p && !kept.has(p)) { p = byId.get(p)?.parent; }
    return p;
  };
  return steps.filter((s) => kept.has(s.id)).map((s) => {
    const parent = up(s.parent);
    const { parent: _old, ...rest } = s;
    // 중간 단계를 건너뛰고 이은 화살표는 gap 으로 표시해 점선으로 그린다
    return parent ? { ...rest, parent, ...(parent !== s.parent ? { gap: true } : {}) } : rest;
  });
}

export function foldTables(steps: PackFlowStep[], expanded: ReadonlySet<string>): Step[] {
  const tables = new Map<string, number>();
  for (const s of steps) {
    if (s.kind === "table" && s.parent) { tables.set(s.parent, (tables.get(s.parent) ?? 0) + 1); }
  }
  const out: Step[] = [];
  const seen = new Map<string, number>();
  for (const s of steps) {
    const total = s.kind === "table" && s.parent ? tables.get(s.parent) ?? 0 : 0;
    if (total <= TABLE_FOLD || !s.parent || expanded.has(s.parent)) { out.push(s); continue; }
    const n = (seen.get(s.parent) ?? 0) + 1;
    seen.set(s.parent, n);
    if (n < TABLE_FOLD) { out.push(s); continue; }
    if (n === TABLE_FOLD) {
      out.push({ id: `fold:${s.parent}`, kind: "table", label: "", source: s.source, parent: s.parent, folded: total - (TABLE_FOLD - 1) });
    }
  }
  return out;
}

interface Placed {
  step: Step;
  lane: Lane;
  col: number;
  row: number; // sub-row inside the lane (two steps in one column of a lane)
  parent?: Placed;
}

/**
 * 자리: 상자마다 열(col)은 "부모 열 이상, 그 층에서 아직 빈 다음 열" — 호출 순서가 왼쪽에서 오른쪽으로 흐르고,
 * 자식은 부모 아래(다른 층)나 오른쪽(같은 층)에 선다. 같은 층·같은 열에 둘이 오면 그 층 안에서 아래 줄로.
 * DB·외부 층 상자(표)는 wrap 이 0 이면 부모 열에 세로로 쌓고, 아니면 부모 열부터 오른쪽으로 wrap 개씩 가로로 놓고 넘치면 아래 줄로(도표가 낮아진다).
 */
export function place(steps: Step[], wrap = 0): { placed: Placed[]; cols: number; rows: Record<Lane, number> } {
  const byId = new Map<string, Placed>();
  const nextCol: Record<Lane, number> = { screen: 0, api: 0, service: 0, data: 0 };
  const rows: Record<Lane, number> = { screen: 0, api: 0, service: 0, data: 0 };
  const used = new Map<string, number>(); // lane:col → rows used
  const placed: Placed[] = [];
  // 가로로 놓는 표: 부모마다 첫 열과 지금까지 놓은 수
  const shelf = new Map<string, { base: number; n: number }>();
  let prevCaller: Placed | undefined;
  for (const s of steps) {
    const lane = laneOf(s);
    const parent = s.parent ? byId.get(s.parent) : s.caller ? undefined : prevCaller;
    const sameLane = parent?.lane === lane;
    const min = parent ? parent.col + (sameLane ? 1 : 0) : 0;
    let col = Math.max(min, lane === "data" ? min : nextCol[lane]);
    let at: number | undefined;
    if (lane === "data" && wrap > 0) {
      const k = s.parent ?? "";
      const sh = shelf.get(k) ?? { base: Math.max(min, nextCol.data), n: 0 };
      shelf.set(k, { base: sh.base, n: sh.n + 1 });
      col = sh.base + (sh.n % wrap);
      at = Math.floor(sh.n / wrap);
    }
    const key = `${lane}:${col}`;
    const row = Math.max(at ?? 0, used.get(key) ?? 0);
    used.set(key, row + 1);
    rows[lane] = Math.max(rows[lane], row + 1);
    nextCol[lane] = Math.max(nextCol[lane], col + 1);
    const p: Placed = { step: s, lane, col, row, parent };
    byId.set(s.id, p);
    placed.push(p);
    if (s.caller) { prevCaller = p; }
  }
  // 사슬 첫 단계(API)는 부모 없이 오면 호출자에 잇는다
  const first = placed.find((p) => !p.step.caller && !p.parent);
  if (first && prevCaller) { first.parent = prevCaller; }
  const cols = Math.max(1, ...placed.map((p) => p.col + 1));
  return { placed, cols, rows };
}

const LABEL_W = 64;
/** 상자 최소 높이(종류 줄 · 이름 두 줄 · 파일 줄). 글이 더 길면 그 층 상자들이 다 같이 늘어난다(잘라 내지 않는다, 감사 r7 S3) */
const BOX_H = 72;
/** 상자 안 위아래 여백 + 테두리 — 잰 글 높이에 더한다 */
const BOX_PAD = 14;
const ROW_GAP = 16;
const LANE_PAD = 14;
/** 칸이 많으면 이 폭까지 좁혀 PC 카드 폭 안에 다 들어오게 한다(이름은 낱말 경계에서 접혀 상자가 세로로 는다) */
const MIN_COL = 104;
/** 칸이 적으면 상자를 이만큼까지 넓혀 놓인 폭을 쓴다 */
const MAX_COL = 320;
/** 칸 사이 틈 — 칸이 좁아지면 틈부터 줄여 상자 폭을 지킨다 */
const COL_GAP = 26;
const COL_GAP_TIGHT = 14;
const TIGHT_COL = 160;

/** 도표 칸의 안쪽 폭(테두리 뺀 contentRect). 도표는 이 폭(= 카드 콘텐츠 폭)을 넘지 않는다 — 모자라면 칸 안 가로 스크롤. */
function useWidth<T extends HTMLElement>(): [React.RefObject<T>, number] {
  const ref = useRef<T>(null);
  const [width, setWidth] = useState(0);
  useEffect(() => {
    const el = ref.current;
    if (!el) { return undefined; }
    const ro = new ResizeObserver(([entry]) => setWidth(entry?.contentRect.width ?? 0));
    ro.observe(el);
    setWidth(el.clientWidth);
    return () => ro.disconnect();
  }, []);
  return [ref, width];
}

/** 표 상자는 이름 한 줄이라 낮게 — 표가 여럿 쌓여도 도표가 길어지지 않게(외부 호출 상자가 있으면 잰 높이로 는다) */
const TABLE_H = 40;
const MIN_BOX: Record<Lane, number> = { screen: BOX_H, api: BOX_H, service: BOX_H, data: TABLE_H };

/**
 * 층마다 상자 높이 = 그 층에서 글이 가장 긴 상자(잘라 내지 않고 낱말 경계에서 접은 높이). 그린 뒤 재서 다르면 한 번 더 그린다.
 * signature = 글이나 상자 폭을 바꾸는 입력(단계·놓인 폭·언어) — 바뀔 때와 글꼴을 다 받은 뒤에 다시 잰다.
 */
function useBoxHeights(stage: React.RefObject<HTMLElement>, signature: string): Record<Lane, number> {
  const [heights, setHeights] = useState(MIN_BOX);
  const [fonts, setFonts] = useState(0);
  useEffect(() => {
    let live = true;
    void document.fonts?.ready.then(() => { if (live) { setFonts((n) => n + 1); } });
    return () => { live = false; };
  }, []);
  useLayoutEffect(() => {
    const el = stage.current;
    if (!el) { return; }
    const next = { ...MIN_BOX };
    el.querySelectorAll<HTMLElement>("[data-flow-lane]").forEach((box) => {
      const lane = box.dataset.flowLane as Lane;
      const content = box.querySelector<HTMLElement>("[data-flow-content]");
      if (content && lane in next) { next[lane] = Math.max(next[lane], Math.ceil(content.offsetHeight) + BOX_PAD); }
    });
    if (LANES.some((l) => next[l] !== heights[l])) { setHeights(next); }
  }, [stage, heights, signature, fonts]);
  return heights;
}

interface Geometry {
  colW: number;
  gap: number;
  boxW: number;
  boxH: Record<Lane, number>;
  laneTop: Record<Lane, number>;
  laneH: Record<Lane, number>;
  height: number;
  width: number;
}

function geometry(cols: number, rows: Record<Lane, number>, avail: number, boxH: Record<Lane, number> = MIN_BOX): Geometry {
  const colW = Math.max(MIN_COL, Math.min(MAX_COL, Math.floor((avail - LABEL_W) / cols)));
  const laneTop = {} as Record<Lane, number>;
  const laneH = {} as Record<Lane, number>;
  let y = 0;
  for (const lane of LANES) {
    const n = Math.max(rows[lane], 1);
    laneTop[lane] = y;
    laneH[lane] = LANE_PAD * 2 + n * boxH[lane] + (n - 1) * ROW_GAP;
    y += laneH[lane];
  }
  const gap = colW < TIGHT_COL ? COL_GAP_TIGHT : COL_GAP;
  return { colW, gap, boxW: colW - gap, boxH, laneTop, laneH, height: y, width: LABEL_W + cols * colW };
}

function boxAt(g: Geometry, p: Placed) {
  const x = LABEL_W + p.col * g.colW + g.gap / 2;
  const h = g.boxH[p.lane];
  const y = g.laneTop[p.lane] + LANE_PAD + p.row * (h + ROW_GAP);
  return { x, y, w: g.boxW, h };
}

/** 부모 → 자식 꺾은선: 같은 층이면 오른쪽 가운데에서 왼쪽 가운데로, 다른 층이면 아래(위)로 내려가 옆으로 간다. */
function edgePath(g: Geometry, from: Placed, to: Placed): { d: string; mid: { x: number; y: number } } {
  const a = boxAt(g, from);
  const b = boxAt(g, to);
  if (from.lane === to.lane) {
    const y1 = a.y + a.h / 2;
    const y2 = b.y + b.h / 2;
    const x1 = a.x + a.w;
    const x2 = b.x;
    const mx = x1 + (x2 - x1) / 2;
    return { d: `M ${x1} ${y1} H ${mx} V ${y2} H ${x2 - 2}`, mid: { x: mx, y: (y1 + y2) / 2 } };
  }
  const down = LANES.indexOf(to.lane) > LANES.indexOf(from.lane);
  if (down && to.row > 0) {
    // 같은 열 아래 줄 상자: 위 상자를 뚫지 않게 왼쪽 옆으로 내려가 옆구리로 들어간다
    const x1 = a.x + Math.min(a.w / 2, 28);
    const top = g.laneTop[to.lane] + LANE_PAD / 2;
    const side = b.x - 9;
    const ym = b.y + b.h / 2;
    return { d: `M ${x1} ${a.y + a.h} V ${top} H ${side} V ${ym} H ${b.x - 2}`, mid: { x: side, y: top } };
  }
  const x1 = a.x + Math.min(a.w / 2, 28);
  const y1 = down ? a.y + a.h : a.y;
  const y2 = down ? b.y : b.y + b.h;
  const x2 = b.x + Math.min(b.w / 2, 28);
  const my = down ? y2 - LANE_PAD / 2 - 2 : y2 + LANE_PAD / 2 + 2;
  return { d: `M ${x1} ${y1} V ${my} H ${x2} V ${down ? y2 - 2 : y2 + 2}`, mid: { x: (x1 + x2) / 2, y: my } };
}

function StepBox({ p, g, cited, open, crossRepo, biz, onOpen }: { p: Placed; g: Geometry; cited: boolean; open: boolean; crossRepo: boolean; biz?: string; onOpen: () => void }) {
  const t = useT();
  const s = p.step;
  const box = boxAt(g, p);
  const style = { left: box.x, top: box.y, width: box.w, height: box.h };
  if (s.folded) {
    return (
      <button type="button" onClick={onOpen} style={style}
        className={cn("absolute flex items-center justify-center border border-dashed border-line-strong bg-canvas text-sm text-fg-secondary hover:bg-canvas-hover hover:text-fg", focusRing)}>
        {t("ask.flow.tables_more", { count: s.folded })}
      </button>
    );
  }
  const [owner, name] = memberParts(s);
  return (
    <button type="button" onClick={onOpen} aria-pressed={open} title={`${biz ? `${biz}\n` : ""}${s.label}${s.sub ? `\n${s.sub}` : ""}`} style={style} data-flow-lane={p.lane}
      className={cn("absolute flex flex-col justify-center overflow-hidden border bg-canvas-elevated px-2 text-left", focusRing,
        open ? "border-accent ring-2 ring-accent" : cited ? "border-accent" : "border-line-strong",
        s.kind === "table" ? "border-l-4 border-l-success" : s.kind === "route" ? "border-l-4 border-l-warning" : s.caller ? "border-l-4 border-l-accent" : "",
        "hover:bg-canvas-hover")}>
      {/* 어느 줄도 잘라 내지 않는다 — 낱말 경계(<wbr>)에서 접고, 그래도 안 들어가는 한 낱말만 글자 사이에서. 상자 높이는 층마다 잰 글 높이(useBoxHeights) */}
      <span data-flow-content className="flex shrink-0 flex-col gap-0.5">
        {/* 근거 번호 없는 표는 종류 줄 없이 이름 한 줄(초록 왼쪽 막대가 표임을 알린다) */}
        {s.kind === "table" && !s.ref ? null : (
          <span className="flex items-baseline gap-1 text-[11px] leading-4 text-fg-muted">
            {/* 종류가 줄 이름과 같으면(화면 줄의 화면 등) 되풀이하지 않는다 */}
            {t(KIND_LABEL[s.kind]) === t(LANE_LABEL[p.lane]) ? null : <span>{t(KIND_LABEL[s.kind])}</span>}
            {s.ref ? <span className={cn("ml-auto shrink-0 font-mono", cited ? "text-accent-text" : "")}>{s.ref}</span> : null}
          </span>
        )}
        {/* 업무 이름이 있으면 그것을 먼저 크게, 코드 이름은 그 아래 작게 */}
        {biz ? <span data-flow-biz className="break-words text-sm font-semibold leading-5 text-fg">{biz}</span> : null}
        {owner ? <span data-flow-owner aria-hidden="true" className="break-words font-mono text-xs leading-4 text-fg-muted">{breakable(owner)}</span> : null}
        {/* 보이는 이름은 주인·이름으로 나누고 낱말 경계에서 접는다 — 읽기 프로그램에는 나누기 전 이름 하나로 */}
        <span data-flow-name aria-hidden={owner ? true : undefined} className={cn("break-words font-mono text-xs leading-4", biz ? "text-fg-secondary" : "font-semibold text-fg")}>
          {breakable(name)}
        </span>
        {owner ? <span className="sr-only">{s.label}</span> : null}
        {/* 표는 스키마 파일 이름(모두 같다) 대신 이름만 — 다른 저장소로 넘어갈 때만 저장소를 적는다 */}
        {/* 칸이 좁으면(PC 카드 폭에 맞춰 줄인 때) 파일 줄은 뺀다 — 누르면 아래 펼침에, 저장소는 건너는 화살표 이름표에 있다 */}
        {(s.kind === "table" && !crossRepo) || g.colW < TIGHT_COL ? null : (
          <span data-flow-place className={cn("break-words text-[11px] leading-4", crossRepo ? "font-semibold text-accent-text" : "text-fg-muted")}>{breakable(crossRepo ? s.source : fileLabel(s.sub) || s.source)}</span>
        )}
      </span>
    </button>
  );
}

/**
 * [이걸 바꾸면?]의 결과 자리: 기능 페이지 안이면 그 페이지의 영향 구역(주소는 그대로 — 셸이 맨 위로 튀지 않게),
 * 묻기에서는 그 코드가 든 기능 페이지(`?run=`). 든 기능이 없으면 버튼이 없다.
 */
function useShowImpact(): { can: (target: string) => boolean; show: (target: string, run: string) => void } {
  const here = useShownRunContext();
  const navigate = useNavigate();
  const ws = useCurrentWorkspace().workspace?.id ?? null;
  const features = useFeatures(here ? null : ws).data?.features ?? [];
  if (here) {
    return { can: () => true, show: (_target, run) => here.show(run, null) };
  }
  return {
    can: (target) => Boolean(featureOfTarget(features, target)),
    show: (target, run) => {
      const f = featureOfTarget(features, target);
      if (f) { navigate(featureHref(f.id, run)); }
    },
  };
}

function StepDetail({ step, item, verify, onClose }: { step: PackFlowStep; item?: NonNullable<Pack["items"]>[number]; verify?: Verify; onClose: () => void }) {
  const t = useT();
  const { workspace } = useCurrentWorkspace();
  const start = useStartImpact(workspace?.id ?? "");
  const showImpact = useShowImpact();
  const target = step.target;
  return (
    <section aria-label={t("ask.flow.detail", { label: step.label })} className="flex flex-col gap-2 border border-accent bg-canvas p-3">
      <div className="flex flex-wrap items-center gap-2">
        <span className="text-xs text-fg-secondary">{t(KIND_LABEL[step.kind])}</span>
        <span className="min-w-0 truncate font-mono text-sm font-semibold text-fg">{step.label}</span>
        <span className="text-xs text-fg-muted">{step.source}{step.sub ? ` · ${step.sub}` : ""}</span>
        <span className="ml-auto flex items-center gap-2">
          {target && showImpact.can(target) ? (
            <Button size="sm" variant="primary" disabled={start.isPending || !workspace}
              onClick={() => start.mutate({ kind: "symbols", targets: [target] }, { onSuccess: (run) => showImpact.show(target, run.id) })}>
              {start.isPending ? t("ask.flow.change_starting") : t("ask.flow.change")}
            </Button>
          ) : null}
          <Button size="sm" variant="ghost" onClick={onClose}>{t("ask.flow.close")}</Button>
        </span>
      </div>
      {item ? <EvidenceOpen item={{ evidence: item.evidence, verify }} index={Number(item.ref.slice(1)) - 1} onClose={onClose} /> : (
        <p className="text-xs text-fg-muted">{t("ask.flow.no_code")}</p>
      )}
    </section>
  );
}

/** 흐름도를 그릴 사슬이 있나(두 단계 이상). 답 화면이 흐름도 줄을 따로 둘지 정할 때 쓴다. */
export const hasFlow = (pack?: Pack) => (pack?.flow?.steps.length ?? 0) >= 2;

/**
 * flow 를 따로 주면(기능 페이지) 근거 묶음 없이 그 사슬만 그린다 — 상자를 눌러도 코드 발췌는 없고 [이걸 바꾸면?]·지도 링크만.
 * title 은 흐름도 제목(기본 "동작 흐름"). 늘 놓인 칸 폭을 쓰고 화면 밖으로 튀어나가지 않는다(넓으면 칸 안에서 가로 스크롤).
 * wide 는 옛 호출이 타입을 통과하게만 남긴 자리 — 더는 아무 일도 하지 않는다.
 */
/** 질문에 맞는 다른 API — 그 API 의 기능 페이지로(기능이 없으면 이름만). */
function OtherFlow({ start, label }: { start: string; label: string }) {
  const ws = useCurrentWorkspace().workspace?.id ?? null;
  const f = featureOfRoute(useFeatures(ws).data?.features ?? [], start);
  if (!f) { return <span className="font-mono text-fg-secondary">{label}</span>; }
  return <AppLink to={featureHref(f.id)} className="font-mono text-fg-secondary underline-offset-2 hover:underline">{label}</AppLink>;
}

/** onMore 가 있으면 숨은 단계를 이 자리에서 펼치는 버튼(기능 페이지), 없으면 숨은 단계 수만 글로(묻기). */
export function AnswerFlow({ claims = [], pack, flow: given, title, hideTitle, names, onMore, onClose }: { claims?: AnswerClaim[]; pack?: Pack; flow?: PackFlow | null; title?: string; hideTitle?: boolean; wide?: boolean; names?: Record<string, string>; onMore?: () => void; onClose?: () => void }) {
  const t = useT();
  const [open, setOpen] = useState<string | null>(null);
  const [expanded, setExpanded] = useState<ReadonlySet<string>>(() => new Set());
  const [ref, avail] = useWidth<HTMLDivElement>();
  const stage = useRef<HTMLDivElement>(null);
  const [all, setAll] = useState(false);
  const [edge, setEdge] = useState({ left: false, right: false });
  const onEdges = () => {
    const el = ref.current;
    if (!el) { return; }
    const left = el.scrollLeft > 1;
    const right = el.scrollLeft + el.clientWidth < el.scrollWidth - 1;
    setEdge((v) => (v.left === left && v.right === right ? v : { left, right }));
  };
  // 폭·내용이 바뀔 때마다 다시 잰다(같으면 상태를 바꾸지 않아 다시 그리지 않는다)
  useEffect(() => { onEdges(); });
  const flowSteps = given?.steps ?? pack?.flow?.steps;
  const boxH = useBoxHeights(stage, `${(flowSteps ?? []).map((s) => s.id).join(",")}|${[...expanded].join(",")}|${avail}|${t("ask.flow.kind.function")}|${Object.keys(names ?? {}).length}|${all}`);
  const flow = given ?? pack?.flow;
  // 묻기 답에서는 답에 나온 단계만 먼저(폭에 들어오게), 나머지는 "단계 n개 더 보기"로. 기능 페이지(given)는 사슬 그대로
  const focused = useMemo(() => {
    if (!flow || given) { return null; }
    const refs = new Set(claims.flatMap((c) => (c.evidence ?? []).map((e) => e.ref)));
    const keep = (s: PackFlowStep) => Boolean(s.ref && (refs.has(s.ref) || names?.[s.ref]));
    const out = focusSteps(flow.steps, keep);
    const hidden = flow.steps.filter((s) => s.kind !== "table").length - out.filter((s) => s.kind !== "table").length;
    return hidden > 0 && out.filter((s) => s.kind !== "table").length >= 2 ? { steps: out, hidden } : null;
  }, [flow, given, claims, names]);
  const shown = focused && !all ? focused.steps : flow?.steps;
  const steps = useMemo(() => (shown ? foldTables(shown, expanded) : []), [shown, expanded]);
  const fit = avail || 960;
  // 표는 폭이 되는 만큼 가로로 놓는다(세로로 쌓으면 도표만 길어진다): 상자가 좁은 칸(TIGHT_COL)보다 작아지지 않는 가장 넓은 줄 —
  // 한 줄에 다 안 들어가면 그 개수씩 아래 줄로. 쌓아도 이미 넓은 도표면 열을 더 늘리지 않는다
  const layout = useMemo(() => {
    const stacked = place(steps, 0);
    const fits = Math.max(stacked.cols, Math.floor((fit - LABEL_W) / TIGHT_COL));
    const most = Math.max(0, ...[...steps.reduce((m, s) => (laneOf(s) === "data" ? m.set(s.parent ?? "", (m.get(s.parent ?? "") ?? 0) + 1) : m), new Map<string, number>()).values()]);
    for (let w = most; w > 1; w--) {
      const flat = place(steps, w);
      if (flat.cols <= fits) { return flat; }
    }
    return stacked;
  }, [steps, fit]);
  if (!flow || flow.steps.length < 2) { return null; }
  const g = geometry(layout.cols, layout.rows, fit, boxH);
  const citedRefs = new Set(claims.flatMap((c) => (c.evidence ?? []).map((e) => e.ref)));
  const openStep = open ? flow.steps.find((s) => s.id === open) : undefined;
  const item = openStep?.ref ? pack?.items?.find((it) => it.ref === openStep.ref) : undefined;
  const verify = openStep?.ref ? claims.flatMap((c) => c.evidence ?? []).find((e) => e.ref === openStep.ref)?.verify : undefined;
  const edges = layout.placed.filter((p) => p.parent).map((p) => ({ p, from: p.parent!, cross: p.parent!.step.source !== p.step.source && !p.step.folded }));
  const repos = [...new Set(flow.steps.map((s) => s.source))];
  const external = steps.some((s) => s.kind === "http");
  // 같은 근거 번호의 업무 이름은 흐름에서 처음 나온 상자에만 단다(위아래 층에 같은 제목이 겹치지 않게)
  const bizFirst = new Map<string, string>();
  {
    const seenRef = new Set<string>();
    for (const p of layout.placed) {
      const ref = p.step.ref;
      const n = ref ? names?.[ref] : undefined;
      if (!ref || !n || seenRef.has(ref)) { continue; }
      seenRef.add(ref);
      bizFirst.set(p.step.id, n);
    }
  }
  const width = Math.max(g.width, fit);
  const onBox = (s: Step) => {
    if (s.folded && s.parent) {
      const parent = s.parent;
      setExpanded((prev) => new Set(prev).add(parent));
      return;
    }
    setOpen((v) => (v === s.id ? null : s.id));
  };
  return (
    <section aria-label={title ?? t("ask.section.callflow")} className="flex min-w-0 flex-col gap-2">
      <div className="flex flex-wrap items-baseline gap-x-3 gap-y-1">
        {hideTitle ? null : <h3 className="text-sm font-semibold text-fg">{title ?? t("ask.section.callflow")}</h3>}
        {/* 제목을 숨긴 자리(동작 순서 카드 안)에서는 묶음 이름도 카드 안 소제목 급으로 낮춘다(감사 N-02) */}
        <span className={hideTitle ? cn("font-mono", REPORT_SUBHEAD_TEXT) : "font-mono text-sm text-fg"}>{flow.label}</span>
        <span className="text-xs text-fg-muted">{t("ask.flow.basis")}</span>
        {repos.length > 1 ? <span className="text-xs text-accent-text">{t("ask.flow.repos", { count: repos.length })}</span> : null}
        {flow.more > 0 && !onMore ? <span className="text-xs text-fg-muted">{t("ask.flow.more", { count: flow.more })}</span> : null}
        {onClose ? (
          <button type="button" aria-expanded onClick={onClose} className={cn("ms-auto text-xs text-fg-secondary underline-offset-2 hover:underline", focusRing)}>{t("ask.rail.chart_hide")}</button>
        ) : null}
      </div>
      {/* 도표 칸 = 카드 콘텐츠 폭(max-w-full) — 넓은 화면에서 늘어나는 폭도 이 안에서만 쓴다(카드 밖으로 나가지 않는다) */}
      {/* 가로로 넘치면(폰) 아직 안 본 쪽 가장자리를 흐리게 — 잘린 게 아니라 밀어 볼 수 있다는 표시 */}
      <div className="relative min-w-0">
      <div ref={ref} data-flow-stage onScroll={onEdges} className="w-full max-w-full overflow-x-auto border border-line bg-canvas">
        <div ref={stage} className="relative" style={{ width, height: g.height }}>
          {LANES.map((lane, i) => (
            <div key={lane} aria-hidden="true" className={cn("absolute left-0 right-0 border-line-subtle", i > 0 && "border-t", i % 2 === 1 && "bg-canvas-subtle")}
              style={{ top: g.laneTop[lane], height: g.laneH[lane] }}>
              <span className="absolute left-2 top-2 w-12 text-xs font-semibold leading-4 text-fg-secondary">{t(laneLabel(lane, external))}</span>
            </div>
          ))}
          <svg aria-hidden="true" className="pointer-events-none absolute inset-0" width={width} height={g.height}>
            <defs>
              <marker id="af-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0 L8,4 L0,8 z" fill="var(--color-border-strong)" /></marker>
              <marker id="af-arrow-x" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto"><path d="M0,0 L8,4 L0,8 z" fill="var(--color-accent)" /></marker>
            </defs>
            {edges.map(({ p, from, cross }) => {
              const { d } = edgePath(g, from, p);
              return <path key={p.step.id} d={d} fill="none" data-flow-gap={p.step.gap ? true : undefined} stroke={cross ? "var(--color-accent)" : "var(--color-border-strong)"} strokeWidth={cross ? 2.5 : 1.25}
                strokeDasharray={p.step.gap ? "5 4" : undefined} markerEnd={`url(#${cross ? "af-arrow-x" : "af-arrow"})`} />;
            })}
          </svg>
          {edges.filter((e) => e.cross).map(({ p, from }) => {
            const { mid } = edgePath(g, from, p);
            return (
              <span key={`x-${p.step.id}`} className="pointer-events-none absolute z-10 -translate-y-1/2 whitespace-nowrap border border-accent bg-canvas px-1 text-[11px] leading-4 text-accent-text"
                style={{ left: mid.x + 8, top: mid.y }}>→ {p.step.source}</span>
            );
          })}
          {/* 표로 가는 화살표에는 읽기·쓰기 이름표를 화살촉 옆(상자 윗변)에 단다 */}
          {edges.map(({ p }) => {
            const verb = verbKey(p.step);
            if (!verb) { return null; }
            const box = boxAt(g, p);
            const write = Boolean(p.step.op) && p.step.op !== "select";
            return (
              <span key={`v-${p.step.id}`} className={cn("pointer-events-none absolute z-10 -translate-y-1/2 whitespace-nowrap border bg-canvas px-1 text-[11px] leading-4",
                write ? "border-warning text-warning" : "border-line-strong text-fg-secondary")}
                style={{ left: box.x + Math.min(box.w / 2, 28) + 8, top: box.y }}>{t(verb)}</span>
            );
          })}
          {layout.placed.map((p) => (
            <StepBox key={p.step.id} p={p} g={g} cited={Boolean(p.step.ref && citedRefs.has(p.step.ref))} open={open === p.step.id}
              crossRepo={Boolean(p.parent && p.parent.step.source !== p.step.source) || (p.step.caller ?? false)}
              biz={bizFirst.get(p.step.id)}
              onOpen={() => onBox(p.step)} />
          ))}
        </div>
      </div>
      {edge.left ? <span aria-hidden="true" data-flow-edge="left" className="pointer-events-none absolute inset-y-px left-px w-8" style={{ background: "linear-gradient(to right, var(--color-bg), transparent)" }} /> : null}
      {edge.right ? <span aria-hidden="true" data-flow-edge="right" className="pointer-events-none absolute inset-y-px right-px w-8" style={{ background: "linear-gradient(to left, var(--color-bg), transparent)" }} /> : null}
      </div>
      {openStep ? <StepDetail key={openStep.id} step={openStep} item={item} verify={verify} onClose={() => setOpen(null)} /> : null}
      {/* 단계 더 보기와 질문에 맞는 다른 API 는 한 줄에 */}
      <div className="flex flex-wrap items-center gap-x-3 gap-y-1 text-xs empty:hidden">
        {focused ? (
          <button type="button" onClick={() => setAll((v) => !v)} className={cn("text-accent-text underline-offset-2 hover:underline", focusRing)}>
            {all ? t("ask.flow.focus") : t("ask.flow.focus_all", { count: focused.hidden })}
          </button>
        ) : null}
        {flow.more > 0 && onMore ? (
          <button type="button" onClick={onMore} className={cn("text-accent-text underline-offset-2 hover:underline", focusRing)}>{t("ask.flow.show_more", { count: flow.more })}</button>
        ) : null}
        {(flow.others ?? []).length > 0 ? (
          <span className="flex flex-wrap items-center gap-x-3 gap-y-1">
            <span className="text-fg-muted">{t("ask.flow.others")}</span>
            {(flow.others ?? []).map((o) => <OtherFlow key={o.start} start={o.start} label={o.label} />)}
          </span>
        ) : null}
      </div>
    </section>
  );
}
