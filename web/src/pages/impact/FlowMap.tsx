import { Fragment, useLayoutEffect, useRef, useState, type CSSProperties, type ReactNode } from "react";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { fitCols, useWidth } from "@/src/shared/lib/useWidth";
import { ReportFold } from "@/src/shared/ui/ReportCard";
import type { AnswerSection, AnswerSentence, AskAnswer, Flow, FlowArea, FlowLayer, FlowLinkKind, Owners, Place, Places } from "./api";
import { Detail, Grade, KINDS, LAYER_NAME, headOf, type Line } from "./answerLine";
import { PlacesList } from "./Places";
import { Problems } from "./Problems";

export { KINDS, headOf, type Line };

/** 카드 안 줄 순서: 정할 것 → 위험 → 고칠 곳. */
const LINE_ORDER: AnswerSection[] = ["decide", "risk", "impact"];
const LAYERS: FlowLayer[] = ["ui", "srv", "data"];
/** 정거장 열 하나의 최소 폭·열 사이 — 그림 칸이 정거장 수만큼 이 폭을 담으면 열로 펼친다(아니면 위아래로 쌓고 ↓) */
const STATION_MIN = 260;
const STATION_GAP = 24;
const LOOSE_GRID: Record<number, string> = { 1: "grid-cols-1", 2: "grid-cols-2", 3: "grid-cols-3" };

/** 짧은 답의 첫 문장(정할 것은 「확인할 문제」 목록이 따로 보인다). */
export function firstSentence(text: string): string {
  const m = /^.+?[.?!](?=\s|$)/s.exec(text.trim());
  return m ? m[0] : text.trim();
}

export interface FlowCard {
  name: string;
  /** 표시용 이름(이름 없는 문장 묶음은 "기타") */
  lines: Line[];
  area?: FlowArea;
}

export interface FlowLayout {
  stations: Array<{ layer: FlowLayer; names: string[]; cards: FlowCard[] }>;
  unreached: FlowCard[];
  /** 흐름이 없을 때(실행이 지워진 답) 그냥 늘어놓는 카드 */
  loose: FlowCard[];
  tests: Line[];
  people: Line[];
}

const score = (c: FlowCard) => c.lines.reduce((s, l) => s + (l.x.section === "decide" ? 100 : l.x.section === "risk" ? 10 : 1), 0);

/**
 * 답 문장과 흐름을 화면 배치로: 정거장마다 매달린 영역 카드(바꾸는 곳 먼저, 그다음 정할 것·위험이 많은 순) ·
 * 호출로 안 닿는 카드 · 테스트와 물어볼 사람(아래 한 줄). 영역 이름 없는 문장은 "기타" 카드(name 이 "").
 */
export function layoutFlow(items: AnswerSentence[], flow: Flow | undefined): FlowLayout {
  const lines = items.map((x, i) => ({ i, x }));
  const byArea = new Map<string, Line[]>();
  for (const l of lines) {
    if (!LINE_ORDER.includes(l.x.section)) { continue; }
    const name = l.x.area?.trim() ?? "";
    byArea.set(name, [...(byArea.get(name) ?? []), l]);
  }
  const areaOf = new Map((flow?.areas ?? []).map((a) => [a.name, a]));
  const cards: FlowCard[] = [...byArea.entries()].map(([name, ls]) => ({
    name,
    lines: [...ls].sort((p, q) => LINE_ORDER.indexOf(p.x.section) - LINE_ORDER.indexOf(q.x.section)),
    area: areaOf.get(name),
  }));
  const order = (cs: FlowCard[]) => [...cs].sort((p, q) => Number(Boolean(q.area?.start)) - Number(Boolean(p.area?.start)) || score(q) - score(p));
  const tests = lines.filter((l) => l.x.section === "test");
  const people = lines.filter((l) => l.x.section === "people");
  if (!flow || flow.stations.length === 0) {
    return { stations: [], unreached: [], loose: order(cards.filter((c) => c.name)).concat(cards.filter((c) => !c.name)), tests, people };
  }
  const stations = LAYERS.flatMap((layer) => {
    const st = flow.stations.find((s) => s.layer === layer);
    return st ? [{ layer, names: st.names, cards: order(cards.filter((c) => c.name && c.area?.station === layer)) }] : [];
  });
  const placed = new Set(stations.flatMap((s) => s.cards));
  const unreached = order(cards.filter((c) => c.name && !placed.has(c))).concat(cards.filter((c) => !c.name));
  return { stations, unreached, loose: [], tests, people };
}

/** 카드 한 줄: 종류 앞말 + 요약 + 확인/추정 · 근거 수. 누르면 그 아래에 원문·근거. */
function LineButton({ line, open, lit, onToggle, answer }: { line: Line; open: boolean; lit: boolean; onToggle: () => void; answer: AskAnswer }) {
  const t = useT();
  const kind = KINDS[line.x.section];
  return (
    // 「확인할 문제」에서 고른 줄은 강조색 바탕(data-line 으로 찾아 굴린다)
    <li data-line={line.i} className={cn("flex min-w-0 flex-col", lit && "-mx-1 bg-accent-subtle px-1")}>
      <button type="button" aria-expanded={open} onClick={onToggle}
        className={cn("flex min-h-touch w-full min-w-0 flex-wrap items-center gap-x-2 py-1 text-left text-sm leading-5 text-fg-secondary hover:text-fg", open && "text-fg", focusRing)}>
        {/* 요약 칸이 좁아지면(카드 폭 < 요약 최소폭 + 메타) 메타가 요약 아래 줄로 내려간다 — 요약이 낱자로 꺾이지 않게 */}
        <span className="line-clamp-2 min-w-0 flex-1 basis-48 break-words">
          {kind ? <span className="mr-1 whitespace-nowrap font-semibold text-fg">{t(kind.label)}</span> : null}{headOf(line.x)}
        </span>{" "}
        <span className="shrink-0 whitespace-nowrap text-xs text-fg-muted"><Grade grade={line.x.grade} /> · {t("impact.answer.refs", { count: line.x.refs.length })}</span>
      </button>
      {open ? <Detail x={line.x} answer={answer} /> : null}
    </li>
  );
}

/** chip: 층 칩을 보일지 — 정거장 열 안의 카드는 열 제목이 이미 층을 말하므로 뺀다(호출로 안 닿는 곳 · 정거장 없는 카드만). */
function Card({ card, open, lit, chip, wide, toggle, answer }: { card: FlowCard; open: Set<number>; lit: number | null; chip: boolean; wide: boolean; toggle: (i: number) => void; answer: AskAnswer }) {
  const t = useT();
  const a = card.area;
  const reached = Boolean(a?.station);
  return (
    <div data-area={card.name} className={cn("relative flex min-w-0 flex-col border px-2 py-1",
      reached || !a ? "border-line bg-canvas-elevated" : "border-dashed border-line-strong bg-canvas")}>
      <div className="flex min-w-0 flex-wrap items-center gap-1">
        <span className="min-w-0 break-words text-sm font-semibold text-fg">{card.name || t("impact.map.other")}</span>
        <span className="ml-auto flex shrink-0 gap-1 text-xs">
          {a?.start ? <span className="border border-fg px-1 font-semibold text-fg">{t("impact.map.change")}</span> : null}
          {a && chip ? <span data-layer={a.layer} className="border border-line px-1 text-fg-secondary">{t(LAYER_NAME[a.layer])}</span> : null}
        </span>
      </div>
      {/* 열로 펼친 그림은 이어짐을 선으로 그리므로 글로는 좁을 때만 */}
      {!wide && (a?.links ?? []).length > 0 ? (
        <p className="text-xs text-fg-secondary">{(a?.links ?? []).map((l) => t("impact.flow.from", { name: l.from })).join(" · ")}</p>
      ) : null}
      <ul className="flex min-w-0 flex-col">
        {card.lines.map((l) => <LineButton key={l.i} line={l} open={open.has(l.i)} lit={lit === l.i} onToggle={() => toggle(l.i)} answer={answer} />)}
      </ul>
    </div>
  );
}

/** 정거장 아래로 매달린 카드 목록: 왼쪽 세로줄에서 카드마다 가지(실선 코드 호출, 점선 같은 표). */
function Branches({ cards, wide, render }: { cards: FlowCard[]; wide: boolean; render: (c: FlowCard) => ReactNode }) {
  // 세로줄 조각은 아래에 실선 가지가 하나라도 남아 있으면 실선(겹친 선 중 실선이 보이는 것과 같게)
  const solidBelow = cards.map((_, k) => cards.slice(k).some((c) => !c.area?.start && c.area?.kind !== "table"));
  const lastBranch = cards.reduce((last, c, k) => (c.area?.start ? last : k), -1);
  return (
    <ul className={cn("flex min-w-0 flex-col gap-2", wide ? "ml-2 pl-4" : "ml-1 pl-3")}>
      {cards.map((c, k) => (
        <li key={c.name} className="relative min-w-0">
          {k <= lastBranch ? (
            <span aria-hidden="true" className={cn("absolute -top-2 border-l-2 border-line-strong", wide ? "-left-4" : "-left-3", k === lastBranch ? "h-7" : "bottom-0", !solidBelow[k] && "border-dashed")} />
          ) : null}
          {c.area?.start ? null : (
            <span aria-hidden="true" className={cn("absolute top-5 border-t-2 border-line-strong", wide ? "-left-4 w-4" : "-left-3 w-3", c.area?.kind === "table" && "border-dashed")} />
          )}
          {render(c)}
        </li>
      ))}
    </ul>
  );
}

export interface Box { left: number; right: number; top: number; bottom: number }

/** 카드 왼쪽 면의 들어가는 높이: 위쪽(top+20)에는 정거장 가지가 붙어 있어 그 아래로. */
const sideY = (b: Box) => Math.max(b.top + 36, b.bottom - 14);
/** 레인 간격: 같은 틈을 지나는 선이 겹치지 않게 나란히. */
const LANE = 5;

/**
 * 영역끼리 이어짐 선의 꺾은 경로(점 목록). 세로로 달리는 구간은 카드 사이 틈(출발 카드 오른쪽 6px 부터, 정거장 세로줄보다 왼쪽)에
 * 레인으로 나란히 두고, 대상 카드에는 가로로 들어가 세로줄을 한 번 직각으로만 건넌다(2026-12-10 감사 F-10: 세로줄·가지와 겹쳐 안 읽힘).
 * lane(기준 x) 은 그 틈에서 몇 번째 선인지 돌려준다.
 */
export function routeCross(p: Box, q: Box, lane: (base: number) => number): Array<[number, number]> {
  const y1 = p.top + 14;
  if (p.right < q.left) {
    // 왼쪽 → 오른쪽: 대상 바로 왼쪽 틈(대상 열의 세로줄보다 왼쪽)에서 내려가 대상 아랫부분 왼쪽 면으로
    const base = Math.round(Math.max(p.right + 6, q.left - 48));
    const x = base + lane(base) * LANE;
    return [[p.right, y1], [x, y1], [x, sideY(q)], [q.left - 1, sideY(q)]];
  }
  if (q.right < p.left) {
    // 오른쪽 → 왼쪽: 출발 카드 아랫부분 왼쪽 면에서 나와 대상 오른쪽 틈을 타고 대상 오른쪽 면 위쪽으로
    const base = Math.round(q.right + 6);
    const x = base + lane(base) * LANE;
    return [[p.left, sideY(p)], [x, sideY(p)], [x, q.top + 14], [q.right + 1, q.top + 14]];
  }
  // 같은 열: 오른쪽 면끼리 바깥 레인으로
  const base = Math.round(Math.max(p.right, q.right) + 6);
  const x = base + lane(base) * LANE;
  return [[p.right, y1], [x, y1], [x, q.top + 14], [q.right + 1, q.top + 14]];
}

/** 꺾은 점 목록을 모서리가 둥근 SVG 경로로. */
export function orthoPath(pts: Array<[number, number]>, r = 6): string {
  const [first, ...rest] = pts;
  if (!first) { return ""; }
  let d = `M${first[0]},${first[1]}`;
  rest.forEach((pt, k) => {
    const prev = pts[k]!, next = pts[k + 2];
    if (!next) { d += ` L${pt[0]},${pt[1]}`; return; }
    const inLen = Math.hypot(pt[0] - prev[0], pt[1] - prev[1]), outLen = Math.hypot(next[0] - pt[0], next[1] - pt[1]);
    const c = Math.min(r, inLen / 2, outLen / 2);
    if (c <= 0) { d += ` L${pt[0]},${pt[1]}`; return; }
    const a = [pt[0] - ((pt[0] - prev[0]) / inLen) * c, pt[1] - ((pt[1] - prev[1]) / inLen) * c];
    const b = [pt[0] + ((next[0] - pt[0]) / outLen) * c, pt[1] + ((next[1] - pt[1]) / outLen) * c];
    d += ` L${a[0]},${a[1]} Q${pt[0]},${pt[1]} ${b[0]},${b[1]}`;
  });
  return d;
}

/** 영역끼리 이어짐: 넓은 화면에서 카드 사이에 곡선(위치는 그려진 카드에서 잰다). root 는 상태로 받는다 — 자식의 layout effect 가 부모 ref 보다 먼저 돈다. */
function CrossLinks({ root, links, show }: { root: HTMLDivElement | null; links: Array<{ from: string; to: string; kind: FlowLinkKind }>; show: boolean }) {
  const [paths, setPaths] = useState<Array<{ d: string; kind: FlowLinkKind }>>([]);
  const [size, setSize] = useState({ w: 0, h: 0 });
  // 선 목록은 매 렌더 새 배열이라 내용(key)이 바뀔 때만 다시 잰다
  const key = links.map((l) => `${l.from}>${l.to}:${l.kind}`).join("|");
  const latest = useRef(links);
  latest.current = links;
  useLayoutEffect(() => {
    const el = root;
    const links = latest.current;
    if (!el || links.length === 0) { return; }
    const draw = () => {
      const o = el.getBoundingClientRect();
      const box = (name: string) => [...el.querySelectorAll<HTMLElement>("[data-area]")].find((n) => n.dataset.area === name)?.getBoundingClientRect();
      const out: Array<{ d: string; kind: FlowLinkKind }> = [];
      const rel = (r: DOMRect): Box => ({ left: r.left - o.left, right: r.right - o.left, top: r.top - o.top, bottom: r.bottom - o.top });
      const lanes = new Map<number, number>();
      for (const l of links) {
        const p = box(l.from), q = box(l.to);
        if (!p || !q || p.width === 0 || q.width === 0) { continue; }
        const route = routeCross(rel(p), rel(q), (base) => { const j = lanes.get(base) ?? 0; lanes.set(base, j + 1); return j; });
        out.push({ d: orthoPath(route), kind: l.kind });
      }
      setPaths(out);
      setSize({ w: el.scrollWidth, h: el.scrollHeight });
    };
    draw();
    const ro = new ResizeObserver(draw);
    ro.observe(el);
    return () => ro.disconnect();
  }, [root, key]);
  if (paths.length === 0 || !show) { return null; }
  return (
    <svg aria-hidden="true" width={size.w} height={size.h} className="pointer-events-none absolute left-0 top-0 overflow-visible">
      <defs>
        <marker id="flow-cross-arrow" viewBox="0 0 8 8" refX="7" refY="4" markerWidth="7" markerHeight="7" orient="auto">
          <path d="M0,0 L8,4 L0,8 z" className="fill-accent" />
        </marker>
      </defs>
      {/* 바탕색 테두리를 먼저 깔아 회색 세로줄·가지 위를 지날 때 선이 끊겨 보이게 */}
      {paths.map((p, i) => <path key={`halo-${i}`} d={p.d} className="fill-none stroke-canvas" strokeWidth={5} />)}
      {paths.map((p, i) => (
        <path key={i} d={p.d} markerEnd="url(#flow-cross-arrow)" className={cn("fill-none stroke-accent", p.kind === "table" && "[stroke-dasharray:4_4]")} strokeWidth={1.5} />
      ))}
    </svg>
  );
}

function Legend({ crosses }: { crosses: boolean }) {
  const t = useT();
  const line = (dashed: boolean, accent = false) => (
    <svg aria-hidden="true" width="28" height="8" className="shrink-0"><path d="M0,4 H28" strokeWidth={2} className={cn(accent ? "stroke-accent" : "stroke-line-strong", dashed && "[stroke-dasharray:4_4]")} /></svg>
  );
  return (
    <p className="flex min-w-0 flex-wrap items-center gap-x-4 gap-y-1 text-xs text-fg-muted">
      <span className="inline-flex items-center gap-1">{line(false)}{t("impact.flow.legend.code")}</span>
      <span className="inline-flex items-center gap-1">{line(true)}{t("impact.flow.legend.table")}</span>
      {crosses ? <span className="inline-flex items-center gap-1">{line(false, true)}{t("impact.flow.legend.cross")}</span> : null}
      <span>{t("impact.flow.legend.unreached")}</span>
      <span>●{t("impact.flow.grade.code")} ○{t("impact.flow.grade.inferred")}</span>
    </p>
  );
}

/** 정거장 머리의 이름: 화면 정거장이면 업무 이름(이름 붙은 화면·영역·기능)을 먼저, 코드 이름은 작게. 다른 층·이름을 못 찾으면 코드 이름만. */
function StationNames({ layer, names, code, nameOfCode }: { layer: FlowLayer; names: string[]; code?: string[]; nameOfCode?: (code: string) => string | null }) {
  const biz = layer === "ui" && nameOfCode && code ? [...new Set(code.map((c) => nameOfCode(c)).filter((n): n is string => Boolean(n)))] : [];
  return (
    <>
      {biz.length > 0 ? <p className="break-words text-sm text-fg">{biz.join(" · ")}</p> : null}
      <p className="break-words text-xs text-fg-muted">{names.join(" · ")}</p>
    </>
  );
}

/**
 * 변경 영향 답(2026-12-11 오너가 고른 「영향받는 곳 전체 목록 중심」): 맨 위 「확인할 문제」(정할 것·위험 전부)와 「얘기할 사람」, 그 아래
 * 「영향받는 곳」 전체 목록(층별, places — 서버가 실행에서 계산), 그다음 접힌 「그림으로 보기」 안에 줄기·가지 흐름(화면 → 서버 → 데이터,
 * 정거장마다 영역 카드, 호출로 안 닿는 곳)·범례·확인할 테스트 문장. 문제 줄을 누르면 그 아래 원문·근거가 펴지고 그 문제가 걸린 곳이 강조된다.
 * 실행이 지워져 목록이 없는 옛 답은 흐름(카드)을 접지 않고 그대로 보인다.
 */
export function FlowAnswer({ answer, flow, owners, places, nameOf, nameOfCode, fullHref }: {
  answer: AskAnswer; flow?: Flow; owners?: Owners; places?: Places; nameOf?: (p: Place) => string | null; nameOfCode?: (code: string) => string | null; fullHref?: string;
}) {
  const t = useT();
  const [root, setRoot] = useState<HTMLDivElement | null>(null);
  const [open, setOpen] = useState<Set<number>>(new Set());
  const [lit, setLit] = useState<number | null>(null);
  const [who, setWho] = useState<string | null>(null);
  const [below, setBelow] = useState<number | null>(null);
  const toggle = (i: number) => setOpen((s) => { const n = new Set(s); if (n.has(i)) { n.delete(i); } else { n.add(i); } return n; });
  const L = layoutFlow(answer.items, flow);
  // 정거장을 열로 펼칠지·호출로 안 닿는 곳을 맨 오른쪽 열로 둘지는 그림 칸의 실제 폭으로(창 폭이 아니라 — Witems 셸 안은 본문이 좁다)
  const [measure, width] = useWidth();
  const fits = (n: number) => width >= n * STATION_MIN + (n - 1) * STATION_GAP;
  const wide = L.stations.length > 0 && fits(L.stations.length);
  const card = (c: FlowCard, chip = true) => <Card card={c} open={open} lit={lit} chip={chip} wide={wide} toggle={toggle} answer={answer} />;
  const crosses = (flow?.areas ?? []).flatMap((a) => (a.links ?? []).map((l) => ({ from: l.from, to: a.name, kind: l.kind })));
  const cols = L.stations.length + (L.unreached.length > 0 ? 1 : 0);
  const side = wide && L.unreached.length > 0 && fits(cols);
  const belowOpen = L.tests.find((l) => l.i === below);
  const list = places && places.list.length > 0 ? places : undefined;
  // 문제 줄: 고르면 그 아래 원문·근거와 걸린 곳 강조, 다시 누르면 풂. 그림의 카드 줄도 펴 둔다(그림을 열면 그 줄이 보인다)
  const pick = (l: Line) => {
    setLit((cur) => (cur === l.i ? null : l.i));
    setOpen((s) => new Set(s).add(l.i));
  };
  const picture = (
    <div ref={measure} className="flex min-w-0 flex-col gap-3">
      {L.stations.length > 0 ? (
        <div ref={setRoot} className="relative min-w-0">
          {/* 정거장 열이 들어갈 폭이면 정거장만 열로, 호출로 안 닿는 곳은 흐름 아래 줄(카드 3열). 한 열이 더 들어가면 맨 오른쪽 열 */}
          <div style={{ "--flow-cols": side ? cols : L.stations.length } as CSSProperties}
            className={cn("relative z-10 grid min-w-0", wide ? "grid-cols-[repeat(var(--flow-cols),minmax(0,1fr))] gap-6" : "grid-cols-1 gap-4")}>
            {L.stations.map((s, k) => (
              <div key={s.layer} className="flex min-w-0 flex-col gap-2">
                {k > 0 && !wide ? <span aria-hidden="true" className="pl-1 text-base leading-none text-fg">↓</span> : null}
                {/* 좁은 화면에서는 상자 대신 밑줄 머리(턴 상자·카드 테두리와 겹치지 않게), 넓은 화면은 정거장 상자 */}
                <div className={cn("relative py-1", wide ? "border-2 bg-canvas-subtle px-2" : "border-b-2", k === 0 ? "border-fg" : "border-line-strong")}>
                  <h4 className="text-sm font-semibold text-fg">{k + 1}. {t(LAYER_NAME[s.layer])}</h4>
                  <StationNames layer={s.layer} names={s.names} code={flow?.stations.find((x) => x.layer === s.layer)?.code} nameOfCode={nameOfCode} />
                  {wide && k < L.stations.length - 1 ? (
                    <svg aria-hidden="true" width="24" height="10" className="absolute -right-6 top-1/2 -translate-y-1/2">
                      <path d="M0,5 H20" strokeWidth={2.5} className="stroke-fg" />
                      <path d="M16,1 L22,5 L16,9 z" className="fill-fg" />
                    </svg>
                  ) : null}
                </div>
                {s.cards.length > 0 ? <Branches cards={s.cards} wide={wide} render={(c) => card(c, false)} /> : null}
              </div>
            ))}
            {L.unreached.length > 0 ? (
              <div className={cn("flex min-w-0 flex-col gap-2", wide && !side && "col-span-full")}>
                <div className={cn("border-dashed border-line-strong py-1", wide ? "border-2 px-2" : "border-b-2")}>
                  <h4 className="text-sm font-semibold text-fg">{t("impact.flow.unreached")} <span className="font-normal text-fg-muted">{L.unreached.length}</span></h4>
                </div>
                <div className={cn("grid min-w-0 gap-2", wide && !side ? LOOSE_GRID[fitCols(width, STATION_MIN, 8, 3)] : "grid-cols-1")}>
                  {L.unreached.map((c) => <Fragment key={c.name}>{card(c)}</Fragment>)}
                </div>
              </div>
            ) : null}
          </div>
          <CrossLinks root={root} links={crosses} show={wide} />
        </div>
      ) : (
        <div className={cn("grid min-w-0 gap-2", LOOSE_GRID[fitCols(width, STATION_MIN, 8, 3)])}>
          {L.loose.map((c) => <Fragment key={c.name}>{card(c)}</Fragment>)}
        </div>
      )}
      {L.stations.length > 0 ? <Legend crosses={wide && crosses.length > 0} /> : null}
      {L.tests.length > 0 ? (
        <div className="flex min-w-0 flex-col gap-1 border-t border-line-subtle pt-2">
          <div className="flex min-w-0 items-baseline gap-3 text-sm">
            <h4 className="shrink-0 whitespace-nowrap font-semibold text-fg">{t("impact.answer.test")}</h4>
            {/* 항목은 제목 옆 별도 틀 — 둘째 줄도 첫 항목과 같은 x 에서 시작 */}
            <div className="flex min-w-0 flex-1 flex-wrap items-baseline gap-x-3 gap-y-1">
              {L.tests.map((l) => (
                <button key={l.i} type="button" aria-expanded={below === l.i} onClick={() => setBelow(below === l.i ? null : l.i)}
                  className={cn("line-clamp-2 min-h-touch min-w-0 break-words text-left text-fg-secondary underline-offset-2 hover:text-fg hover:underline", below === l.i && "text-fg underline", focusRing)}>
                  {l.x.area?.trim() ? <span className="font-semibold text-fg">{l.x.area.trim()} </span> : null}{headOf(l.x)}
                </button>
              ))}
            </div>
          </div>
          {belowOpen ? <Detail x={belowOpen.x} answer={answer} /> : null}
        </div>
      ) : null}
    </div>
  );
  // 한글 낱말 중간에서 줄을 꺾지 않는다(keep-all, 넘치는 긴 토큰만 break-words)
  return (
    // 리포트 칸을 쌓는다(칸 사이 gap-3): 확인할 문제 · 얘기할 사람 · 영향받는 곳 · 그림
    <section aria-label={t("impact.flow.title")} className="flex min-w-0 flex-col gap-3 break-keep">
      <Problems items={answer.items} flow={flow} owners={owners} lit={lit} onPick={pick} answer={answer} who={who} onWho={setWho} />
      {list ? <PlacesList places={list} items={answer.items} nameOf={nameOf ?? (() => null)} lit={lit} who={who} fullHref={fullHref} /> : null}
      {/* 영향받는 곳 목록이 없는 옛 답은 그림이 본문이라 펼친 채 */}
      <ReportFold title={t("impact.flow.picture")} defaultOpen={!list}>{picture}</ReportFold>
      {answer.removed.length > 0 ? <p className="text-xs text-fg-muted">{t("impact.answer.removed", { count: answer.removed.length })}</p> : null}
    </section>
  );
}
