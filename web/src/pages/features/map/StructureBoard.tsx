import { useLayoutEffect, useRef, useState } from "react";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import type { Box, Line, LineKind } from "./structureApi";
import { LINE_KINDS, MORE_BOX, isApp } from "./structureModel";

/** 선 모양 — 색만으로 가르지 않는다: HTTP 실선, DB 굵은 실선, 이벤트·큐 짧은 점선, import 긴 점선, 사용 점선. */
export const LINE_DASH: Record<LineKind, string | undefined> = { http: undefined, db: undefined, event: "3 4", import: "8 4", use: "1 4" };
export const LINE_COLOR: Record<LineKind, string> = {
  http: "var(--color-accent)",
  db: "var(--color-success)",
  event: "var(--color-warning)",
  import: "var(--color-text-secondary)",
  use: "var(--color-text-muted)",
};
const LINE_WIDTH: Record<LineKind, number> = { http: 1.5, db: 2.25, event: 1.75, import: 1.25, use: 1.5 };

/** 상자 강조: selected 고른 것, changed 바뀐 곳, reached 영향이 닿은 곳, dim 흐림. */
export interface BoxMark { selected?: boolean; changed?: boolean; reached?: boolean; dim?: boolean }

interface Props {
  columns: Array<{ id: string; boxes: Box[] }>;
  lines: Line[];
  /** 진하게 그릴 선(없으면 다 보통으로) */
  strong: Set<string> | null;
  selectedLine: string | null;
  marks: (id: string) => BoxMark;
  onBox: (box: Box) => void;
  onEnter: (box: Box) => void;
  onLine: (line: Line) => void;
}

/**
 * 칸마다 상자를 쌓고(왼쪽 사용자 → 오른쪽 외부 서비스), 상자 사이 선을 상자 아래 층에 깐다 — 선이 글자를 덮지 않는다.
 * 선 자리는 그린 뒤 상자 위치를 재서 정한다(FeatureMapBoard 와 같은 방식). 선은 눌러 고를 수 있다(보이지 않는 넓은 띠).
 * 앱 상자는 두 번 누르면 그 앱 안으로 들어간다.
 */
export function StructureBoard({ columns, lines, strong, selectedLine, marks, onBox, onEnter, onLine }: Props) {
  const t = useT();
  const root = useRef<HTMLDivElement>(null);
  const paths = usePaths(root, lines);
  return (
    <div className="min-w-0 overflow-x-auto">
      <div ref={root} className="relative isolate" style={{ minWidth: `${columns.length * 12}rem` }}>
        <svg className="absolute inset-0 z-0 h-full w-full overflow-visible" aria-hidden="true">
          <defs>
            {LINE_KINDS.map((k) => (
              <marker key={k} id={`sm-arrow-${k}`} viewBox="0 0 10 10" refX="9" refY="5" markerUnits="userSpaceOnUse" markerWidth="8" markerHeight="8" orient="auto-start-reverse">
                <path d="M0,0 L10,5 L0,10 z" fill={LINE_COLOR[k]} />
              </marker>
            ))}
          </defs>
          {paths.map((p) => {
            const on = p.line.id === selectedLine || (strong ? strong.has(p.line.id) : false);
            const opacity = p.line.id === selectedLine ? 1 : strong ? (on ? 0.9 : 0.08) : 0.35;
            return (
              <g key={p.line.id}>
                <path d={p.d} fill="none" stroke={LINE_COLOR[p.line.kind]} strokeOpacity={opacity}
                  strokeWidth={LINE_WIDTH[p.line.kind] + (p.line.id === selectedLine ? 1.5 : 0)} strokeDasharray={LINE_DASH[p.line.kind]}
                  markerEnd={on || !strong ? `url(#sm-arrow-${p.line.kind})` : undefined} />
                <path d={p.d} fill="none" stroke="transparent" strokeWidth={10} className="cursor-pointer" pointerEvents="stroke"
                  data-line={p.line.id} onClick={() => onLine(p.line)} />
              </g>
            );
          })}
        </svg>
        <div className="pointer-events-none relative z-10 grid gap-x-12" style={{ gridTemplateColumns: `repeat(${columns.length}, minmax(9rem, 1fr))` }}>
          {columns.map((c) => (
            <section key={c.id} aria-labelledby={`sm-col-${c.id}`} className="flex min-w-0 flex-col gap-2">
              <h3 id={`sm-col-${c.id}`} className="text-xs font-semibold text-fg-secondary">{t(`features.structure.column.${c.id}` as MessageKey)}</h3>
              <ul className="flex flex-col gap-2">
                {c.boxes.map((b) => <BoxButton key={b.id} box={b} mark={marks(b.id)} onBox={onBox} onEnter={onEnter} />)}
              </ul>
            </section>
          ))}
        </div>
      </div>
    </div>
  );
}

function BoxButton({ box: b, mark, onBox, onEnter }: { box: Box; mark: BoxMark; onBox: (b: Box) => void; onEnter: (b: Box) => void }) {
  const t = useT();
  if (b.id === MORE_BOX) {
    // 외부 서비스 접기·펼치기 — files 는 접힌 수(0 이면 펼친 상태)
    const label = b.files > 0 ? t("features.structure.ext_more", { count: b.files }) : t("features.structure.ext_less");
    return (
      <li className="min-w-0">
        <button type="button" data-boxkey={b.id} aria-expanded={b.files === 0} onClick={() => onBox(b)}
          className={cn("pointer-events-auto flex w-full min-w-0 items-center border border-dashed border-line bg-canvas px-2 py-2 text-left text-xs font-semibold text-fg-secondary hover:border-line-strong hover:text-fg", focusRing)}>
          {label}
        </button>
      </li>
    );
  }
  const app = isApp(b.kind);
  const meta = b.kind === "user" ? null
    : b.kind === "db" ? t("features.structure.meta.tables", { count: (b.items?.length ?? 0) + b.more })
      : b.kind === "ext" ? t("features.structure.meta.callers", { count: b.files })
        : b.routes > 0 ? t("features.structure.meta.app_routes", { files: b.files, routes: b.routes })
          : t("features.structure.meta.app", { files: b.files });
  return (
    <li className="min-w-0">
      <button type="button" data-boxkey={b.id} aria-pressed={Boolean(mark.selected)}
        aria-label={app ? t("features.structure.box_aria_app", { name: b.name }) : b.name}
        title={app ? t("features.structure.box_title_app", { name: b.name }) : b.name}
        onClick={() => onBox(b)}
        onDoubleClick={app ? () => onEnter(b) : undefined}
        className={cn("pointer-events-auto flex w-full min-w-0 flex-col items-start gap-1 border bg-canvas-elevated px-2 py-2 text-left transition-opacity hover:border-line-strong", focusRing,
          b.kind === "user" ? "rounded-full px-3" : "",
          b.kind === "ext" ? "border-dashed" : "",
          mark.selected ? "border-fg ring-2 ring-fg" : mark.changed ? "border-danger ring-2 ring-danger" : mark.reached ? "border-warning ring-2 ring-warning" : "border-line",
          mark.dim ? "opacity-35" : "")}>
        <span className="flex w-full min-w-0 items-center gap-2">
          <span className="min-w-0 flex-1 truncate text-xs font-semibold text-fg">{b.name}</span>
          {mark.changed ? <span className="shrink-0 text-xs font-semibold text-danger">{t("features.structure.mark.changed")}</span>
            : mark.reached ? <span className="shrink-0 text-xs font-semibold text-fg-secondary">{t("features.structure.mark.reached")}</span> : null}
        </span>
        {meta ? <span className="w-full truncate text-xs text-fg-muted">{meta}</span> : null}
      </button>
    </li>
  );
}

interface Path { line: Line; d: string }
type Rect = { l: number; t: number; r: number; b: number };

/** 한 변에 여러 선이 몰리면 이만큼씩 비켜 놓는다. */
const LANE = 5;
const LANES = 7;

function usePaths(root: React.RefObject<HTMLDivElement | null>, lines: Line[]): Path[] {
  const [paths, setPaths] = useState<Path[]>([]);
  useLayoutEffect(() => {
    const el = root.current;
    if (!el) { return; }
    const draw = () => {
      const base = el.getBoundingClientRect();
      const rects = new Map<string, Rect>();
      el.querySelectorAll<HTMLElement>("[data-boxkey]").forEach((node) => {
        const r = node.getBoundingClientRect();
        rects.set(node.dataset.boxkey ?? "", { l: r.left - base.left, t: r.top - base.top, r: r.right - base.left, b: r.bottom - base.top });
      });
      const slots = new Map<string, number>();
      const slot = (k: string) => { const n = slots.get(k) ?? 0; slots.set(k, n + 1); return ((n % LANES) - Math.floor(LANES / 2)) * LANE; };
      const yAt = (r: Rect, key: string) => Math.min(r.b - 3, Math.max(r.t + 3, (r.t + r.b) / 2 + slot(key)));
      const out: Path[] = [];
      for (const line of lines) {
        const a = rects.get(line.from);
        const b = rects.get(line.to);
        if (!a || !b) { continue; }
        let d: string;
        if (b.l >= a.r) {
          const ya = yAt(a, `${line.from}:r`);
          const yb = yAt(b, `${line.to}:l`);
          const mx = (a.r + b.l) / 2;
          d = `M${a.r},${ya} C${mx},${ya} ${mx},${yb} ${b.l},${yb}`;
        } else if (a.l >= b.r) {
          const ya = yAt(a, `${line.from}:l`);
          const yb = yAt(b, `${line.to}:r`);
          const mx = (a.l + b.r) / 2;
          d = `M${a.l},${ya} C${mx},${ya} ${mx},${yb} ${b.r},${yb}`;
        } else {
          // 같은 칸: 오른쪽 변에서 나가 오른쪽으로 둥글게 돌아 들어온다
          const ya = yAt(a, `${line.from}:r`);
          const yb = yAt(b, `${line.to}:r`);
          const bulge = Math.max(a.r, b.r) + 16 + Math.min(24, Math.abs(yb - ya) / 8);
          d = `M${a.r},${ya} C${bulge},${ya} ${bulge},${yb} ${b.r},${yb}`;
        }
        out.push({ line, d });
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
