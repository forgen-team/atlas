import { useEffect, useLayoutEffect, useRef, useState } from "react";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import type { Feature, FeatureGroup, MapLinkKind } from "../api";
import { KINDS, type KindCount } from "./featureMapModel";

/** 보드 위 선 하나: 두 끝은 data-mapkey(기능 `f:<id>`, 묶음 머리 `g:<id>`). */
export interface BoardLine {
  from: string;
  to: string;
  kinds: KindCount;
  /** 화살 — 보내는 쪽에서 받는 쪽으로. 두 방향이면 양 끝 */
  arrowTo: boolean;
  arrowFrom: boolean;
  width: number;
  /** 아무것도 안 골랐을 때 까는 묶음 사이 선 — 옅게 */
  faint?: boolean;
}

/** 지금 무엇을 보고 있나: 고른 기능의 이웃(종류마다 수)·고른 묶음의 이웃 묶음. */
export type BoardFocus =
  | { kind: "feature"; id: string; near: Map<string, KindCount> }
  | { kind: "group"; id: string; near: Set<string> };

/** 선 모양 — 색만으로 가르지 않는다: 표 실선, 화면 긴 점선, 이벤트 짧은 점선. */
export const KIND_DASH: Record<MapLinkKind, string | undefined> = { table: undefined, screen: "8 4", event: "2 4" };

export const featureKey = (id: string) => `f:${id}`;
export const groupKey = (id: string) => `g:${id}`;

export const KIND_COLOR: Record<MapLinkKind, string> = {
  table: "var(--color-success)",
  screen: "var(--color-accent)",
  event: "var(--color-warning)",
};

/** 가장 많은 종류(같으면 표 → 화면 → 이벤트). */
export function mainKind(k: KindCount): MapLinkKind {
  return KINDS.reduce((best, x) => (k[x] > k[best] ? x : best), KINDS[0] as MapLinkKind);
}

interface Props {
  groups: Array<{ group: FeatureGroup; members: string[]; neighbors: string }>;
  byFeature: Map<string, Feature>;
  degree: Map<string, number>;
  focus: BoardFocus | null;
  lines: BoardLine[];
  onFeature: (id: string) => void;
  onGroup: (id: string) => void;
  /** 묶음만 보기: 기능 상자를 접고 머리만 둔다(고른 묶음은 펼친다) */
  collapsed: boolean;
}

/**
 * 묶음 영역마다 기능 상자를 다 놓고(세로 칸에 쌓는 배치), 고른 것의 선을 상자 아래 층에 깐다 — 선이 글자를 덮지 않는다.
 * 선 자리는 그린 뒤 상자 위치를 재서 정한다 — 창 폭이 바뀌면 다시 잰다.
 */
export function FeatureMapBoard({ groups, byFeature, degree, focus, lines, onFeature, onGroup, collapsed }: Props) {
  const t = useT();
  const root = useRef<HTMLDivElement>(null);
  const paths = useLinePaths(root, lines);
  // 주소로 고른 채 들어오면(기능 페이지에서 지도로) 고른 상자를 화면에 들인다 — 처음 한 번만
  const first = useRef(focus ? (focus.kind === "feature" ? featureKey(focus.id) : groupKey(focus.id)) : null);
  useEffect(() => {
    const key = first.current;
    first.current = null;
    if (!key) { return; }
    root.current?.querySelector(`[data-mapkey="${CSS.escape(key)}"]`)?.scrollIntoView({ block: "center" });
  }, []);
  const focusGroup = focus?.kind === "group" ? focus : null;
  const focusFeature = focus?.kind === "feature" ? focus : null;
  return (
    <div ref={root} className="relative isolate">
      <svg aria-hidden="true" className="pointer-events-none absolute inset-0 z-0 h-full w-full overflow-visible">
        <defs>
          {KINDS.map((k) => (
            <marker key={k} id={`map-arrow-${k}`} viewBox="0 0 10 10" refX="9" refY="5" markerUnits="userSpaceOnUse" markerWidth="9" markerHeight="9" orient="auto-start-reverse">
              <path d="M0,0 L10,5 L0,10 z" fill={KIND_COLOR[k]} />
            </marker>
          ))}
        </defs>
        {paths.map((p) => (
          <path key={p.key} d={p.d} fill="none" stroke={KIND_COLOR[p.kind]} strokeWidth={p.width} strokeOpacity={p.faint ? 0.5 : 0.8}
            strokeLinejoin="round" strokeDasharray={KIND_DASH[p.kind]}
            markerEnd={p.arrowTo ? `url(#map-arrow-${p.kind})` : undefined}
            markerStart={p.arrowFrom ? `url(#map-arrow-${p.kind})` : undefined} />
        ))}
      </svg>
      <div className="columns-1 gap-6 md:columns-2 2xl:columns-3">
        {groups.map(({ group: g, members, neighbors }) => {
          const groupOn = focusGroup ? focusGroup.id === g.id || focusGroup.near.has(g.id) : true;
          const open = !collapsed || focusGroup?.id === g.id;
          // 흐리게 하기는 머리·본문에 따로 준다 — 영역 전체에 opacity 를 주면 그 영역이 선 층 아래로 내려가 선이 글자를 덮는다
          const dim = groupOn ? "" : "opacity-40";
          return (
            <section key={g.id} aria-labelledby={`map-g-${g.id}`}
              className={cn("mb-4 break-inside-avoid border bg-canvas-elevated",
                focusGroup?.id === g.id ? "border-fg" : "border-line")}>
              <button type="button" id={`map-g-${g.id}`} data-mapkey={groupKey(g.id)}
                aria-pressed={focusGroup?.id === g.id}
                aria-label={t("features.map.region_aria", { name: g.name })}
                onClick={() => onGroup(g.id)}
                className={cn("relative z-10 flex w-full flex-col items-start gap-1 bg-canvas-elevated px-3 py-2 text-left transition-opacity hover:bg-canvas-hover", focusRing,
                  open ? "border-b border-line" : "", dim)}>
                <span className="flex w-full items-baseline justify-between gap-2">
                  <span className="truncate text-sm font-semibold text-fg">{g.name}</span>
                  <span className="shrink-0 text-xs text-fg-muted">{t("features.map.count", { count: members.length })}</span>
                </span>
                {neighbors ? <span className="w-full truncate text-xs text-fg-secondary">{neighbors}</span> : null}
              </button>
              {open ? <ul className={cn("relative z-10 grid grid-cols-[repeat(auto-fill,minmax(8.5rem,1fr))] gap-1 p-2 transition-opacity", dim)}>
                {members.map((id) => {
                  const f = byFeature.get(id);
                  const name = f?.name ?? id;
                  const n = degree.get(id) ?? 0;
                  const selected = focusFeature?.id === id;
                  const near = focusFeature?.near.get(id);
                  const faded = focusFeature ? !selected && !near : false;
                  const color = near ? KIND_COLOR[mainKind(near)] : undefined;
                  return (
                    <li key={id} className="min-w-0">
                      <button type="button" data-mapkey={featureKey(id)}
                        aria-pressed={selected}
                        aria-label={t("features.map.feature_aria", { name, count: n })}
                        title={f?.line ? `${name} — ${f.line}` : name}
                        onClick={() => onFeature(id)}
                        style={color ? { borderColor: color, background: `color-mix(in srgb, ${color} 14%, var(--color-bg-elevated))` } : undefined}
                        className={cn("flex h-8 w-full min-w-0 items-center gap-2 border px-2 text-left text-xs transition-opacity hover:border-line-strong", focusRing,
                          selected ? "border-fg bg-canvas font-semibold text-fg ring-2 ring-fg" : "border-line bg-canvas",
                          n === 0 && !selected ? "text-fg-muted" : "text-fg",
                          faded ? "opacity-35" : "")}>
                        <span className="min-w-0 flex-1 truncate">{name}</span>
                        {n > 0 ? <span className="shrink-0 tabular-nums text-xs text-fg-muted">{n}</span> : null}
                      </button>
                    </li>
                  );
                })}
              </ul> : null}
            </section>
          );
        })}
      </div>
    </div>
  );
}

interface Path { key: string; d: string; kind: MapLinkKind; width: number; arrowTo: boolean; arrowFrom: boolean; faint?: boolean }

type Rect = { l: number; t: number; r: number; b: number };
type Side = "l" | "r";

/** 열 사이 틈(columns gap-6 = 24px) — 묶음 사이 선은 이 틈으로 다닌다. */
const GUTTER = 24;
/** 한 틈·한 변에 여러 선이 몰리면 이만큼씩 비켜 놓는다. */
const LANE = 4;
const LANES = 5;

/**
 * 상자 위치를 재서 선 경로를 만든다.
 * 묶음 머리끼리(묶음 사이 선)는 머리 옆 변에서 나와 열 사이 틈을 따라 내려가 상대 머리 옆 변으로 들어간다 — 다른 묶음 본문을 가로지르지 않는다.
 * 기능끼리는 마주 보는 변을 굽은 선으로 잇는다. 선은 상자 아래 층에 깔려 글자를 덮지 않는다.
 */
function useLinePaths(root: React.RefObject<HTMLDivElement | null>, lines: BoardLine[]): Path[] {
  const [paths, setPaths] = useState<Path[]>([]);
  useLayoutEffect(() => {
    const el = root.current;
    if (!el) { return; }
    const draw = () => {
      const base = el.getBoundingClientRect();
      const width = base.width;
      const box = (key: string): Rect | null => {
        const node = el.querySelector(`[data-mapkey="${CSS.escape(key)}"]`);
        if (!node) { return null; }
        const r = node.getBoundingClientRect();
        return { l: r.left - base.left, t: r.top - base.top, r: r.right - base.left, b: r.bottom - base.top };
      };
      type Plan = { line: BoardLine; a: Rect; b: Rect; route: { sa: Side; sb: Side; gx: number } | null };
      const plans: Plan[] = [];
      for (const line of lines) {
        const a = box(line.from);
        const b = box(line.to);
        if (!a || !b) { continue; }
        const both = line.from.startsWith("g:") && line.to.startsWith("g:");
        plans.push({ line, a, b, route: both ? gutterRoute(a, b, width) : null });
      }
      // 같은 변·같은 틈에 몰린 선을 비켜 놓을 자리
      const slots = new Map<string, number>();
      const take = (k: string) => { const n = slots.get(k) ?? 0; slots.set(k, n + 1); return n; };
      const spread = (n: number) => ((n % LANES) - Math.floor(LANES / 2)) * LANE;
      const out: Path[] = [];
      for (const { line, a, b, route } of plans) {
        let d: string;
        if (route) {
          const ya = clampY(a, (a.t + a.b) / 2 + spread(take(`${line.from}:${route.sa}`)));
          const yb = clampY(b, (b.t + b.b) / 2 + spread(take(`${line.to}:${route.sb}`)));
          const gx = route.gx + spread(take(`gx:${Math.round(route.gx)}`));
          const xa = route.sa === "r" ? a.r : a.l;
          const xb = route.sb === "r" ? b.r : b.l;
          d = `M${xa},${ya} L${gx},${ya} L${gx},${yb} L${xb},${yb}`;
        } else {
          const [p, q] = facing(a, b);
          const dx = q.x - p.x;
          const dy = q.y - p.y;
          const horizontal = p.side === "x";
          const c1 = horizontal ? { x: p.x + dx / 2, y: p.y } : { x: p.x, y: p.y + dy / 2 };
          const c2 = horizontal ? { x: q.x - dx / 2, y: q.y } : { x: q.x, y: q.y - dy / 2 };
          d = `M${p.x},${p.y} C${c1.x},${c1.y} ${c2.x},${c2.y} ${q.x},${q.y}`;
        }
        out.push({ key: `${line.from}>${line.to}`, d, kind: mainKind(line.kinds), width: line.width, arrowTo: line.arrowTo, arrowFrom: line.arrowFrom, faint: line.faint });
      }
      setPaths(out);
    };
    draw();
    const ro = new ResizeObserver(draw);
    ro.observe(el);
    return () => ro.disconnect();
  }, [root, lines]);
  return paths;
}

const clampY = (r: Rect, y: number) => Math.min(r.b - 4, Math.max(r.t + 4, y));

/**
 * 묶음 머리 a → b 를 어느 변으로 나와 어느 틈을 탈지.
 * 다른 열이면 서로 마주 보는 변과 그 사이 틈, 같은 열이면 오른쪽 틈(맨 오른쪽 열이면 왼쪽 틈, 한 열뿐이면 영역 안쪽 오른쪽 여백).
 */
function gutterRoute(a: Rect, b: Rect, width: number): { sa: Side; sb: Side; gx: number } {
  if (b.l >= a.r) { return { sa: "r", sb: "l", gx: a.r + GUTTER / 2 }; }
  if (a.l >= b.r) { return { sa: "l", sb: "r", gx: a.l - GUTTER / 2 }; }
  if (a.r + GUTTER <= width) { return { sa: "r", sb: "r", gx: a.r + GUTTER / 2 }; }
  if (a.l >= GUTTER) { return { sa: "l", sb: "l", gx: a.l - GUTTER / 2 }; }
  return { sa: "r", sb: "r", gx: a.r - GUTTER / 2 };
}

/** 두 상자의 마주 보는 변 가운데. 옆으로 떨어져 있으면 좌우 변, 아니면 위아래 변. */
function facing(a: Rect, b: Rect): [{ x: number; y: number; side: "x" | "y" }, { x: number; y: number }] {
  const ay = (a.t + a.b) / 2;
  const by = (b.t + b.b) / 2;
  const ax = (a.l + a.r) / 2;
  const bx = (b.l + b.r) / 2;
  if (b.l >= a.r) { return [{ x: a.r, y: ay, side: "x" }, { x: b.l, y: by }]; }
  if (a.l >= b.r) { return [{ x: a.l, y: ay, side: "x" }, { x: b.r, y: by }]; }
  if (b.t >= a.b) { return [{ x: ax, y: a.b, side: "y" }, { x: bx, y: b.t }]; }
  return [{ x: ax, y: a.t, side: "y" }, { x: bx, y: b.b }];
}
