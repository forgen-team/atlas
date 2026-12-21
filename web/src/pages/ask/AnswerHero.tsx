import { Fragment, useCallback, useLayoutEffect, useRef, useState, type ReactNode } from "react";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { focusSteps } from "./AnswerFlow";
import { fitCols, useWidth } from "@/src/shared/lib/useWidth";
import type { AltScreen } from "./AnswerUses";
import type { AnswerClaim, Hero, HeroItem, HeroKind, PackFlow, PackFlowStep } from "./api";
import { REPORT_SUBHEAD_TEXT, ReportCard } from "@/src/shared/ui/ReportCard";

/**
 * 답의 블록(AI 가 질문 유형에 맞게 고른 입력 값 표 · 동작 단계 · 막히는 조건 · 사람)과 동작 순서.
 * 행마다 받치는 답 문장 번호가 있어 누르면 그 문장이 행 아래에 펼쳐진다. 블록은 한 칸에 모두 보인다(옆 레일·면 바꾸기 없음).
 * 문장 목록을 그리는 법은 답 화면이 준다(renderClaims) — 근거 칩·서랍이 답 문장과 같게.
 */

/** 답 문장 번호(과 refs: 문장 없이 코드에서 읽은 줄의 근거)의 근거 칩·문장. */
export type RenderClaims = (numbers: number[], label: string, refs?: string[]) => ReactNode;

const TITLE: Record<HeroKind, MessageKey> = {
  fields: "ask.hero.title.fields", steps: "ask.hero.title.steps", checks: "ask.hero.title.checks", people: "ask.hero.title.people",
};
const LAYER: Record<string, MessageKey> = {
  screen: "ask.hero.layer.screen", api: "ask.hero.layer.api", process: "ask.hero.layer.process", data: "ask.hero.layer.data", server: "ask.hero.layer.server",
};

/** 블록의 행 수(입력 값 표는 자동으로 붙는 값을 세지 않는다 — 사람이 넣는 값의 수). */
// 보내는 이름이 업무 이름과 띄어쓰기만 다르면 같은 이름 — 아래 줄에 다시 쓰지 않는다
const sameName = (key: string, label: string) => key.replace(/\s/g, "") === label.replace(/\s/g, "");

export function heroCount(h: Hero): number {
  return h.kind === "fields" ? h.items.filter((i) => !i.auto).length : h.items.length;
}

/** 이 답의 블록들: 주인공 먼저, 그다음 다른 면(종류가 겹치지 않게). */
export function heroBlocks(hero?: Hero | null, faces?: Hero[] | null): Hero[] {
  const out: Hero[] = [];
  for (const h of [hero, ...(faces ?? [])]) {
    if (h && h.items.length > 0 && !out.some((x) => x.kind === h.kind)) { out.push(h); }
  }
  return out;
}

/** 첫 화면 단계의 「또는 …」: 업무 이름 없는 화면(파일 이름)은 쓰는 곳과 같은 font-mono text-xs text-fg-secondary. */
function AltLine({ alts }: { alts: AltScreen[] }) {
  const t = useT();
  const [before, after = ""] = t("ask.order.or", { list: "\u0000" }).split("\u0000");
  return (
    <span className="block break-words text-xs text-fg-muted">
      {before}
      {alts.map((a, i) => (
        <Fragment key={i}>{i > 0 ? ", " : null}<span data-alt={a.biz ? "biz" : "file"} className={a.biz ? undefined : "font-mono text-fg-secondary"}>{a.name}</span></Fragment>
      ))}
      {after}
    </span>
  );
}

/** 행 하나: 누르면 받치는 문장을 아래에 편다. */
function useOpen(): [string | null, (id: string) => void] {
  const [open, setOpen] = useState<string | null>(null);
  return [open, (id) => setOpen((v) => (v === id ? null : id))];
}

const rowButton = cn("w-full text-left hover:bg-canvas-hover", focusRing);
const claimsBox = "border-b border-line-subtle bg-canvas-subtle py-2 pl-8 pr-3";

function Caret({ open }: { open: boolean }) {
  return <span aria-hidden="true" className="inline-block w-4 shrink-0 text-fg-muted">{open ? "▾" : "▸"}</span>;
}

/** 입력 값 표: 값(업무 이름 · 보내는 이름) · 형식 · 기본값 · 규칙. 폰 폭에서는 칸이 한 줄씩 쌓인다(가로 스크롤 없음).
 * 하위 값(sub)은 바로 위 상위 값 아래로 접혀 있다가 상위 행을 펴면 함께 보인다 — 첫 화면 높이를 줄인다. */
export function fieldRows(items: HeroItem[]): Array<{ it: HeroItem; i: number; children: Array<{ it: HeroItem; i: number }> }> {
  const rows: Array<{ it: HeroItem; i: number; children: Array<{ it: HeroItem; i: number }> }> = [];
  items.forEach((it, i) => {
    const parent = rows[rows.length - 1];
    if (it.sub && parent) { parent.children.push({ it, i }); } else { rows.push({ it, i, children: [] }); }
  });
  return rows;
}

function FieldsBlock({ items, renderClaims }: { items: HeroItem[]; renderClaims: RenderClaims }) {
  const t = useT();
  const [open, toggle] = useOpen();
  const people = items.filter((i) => !i.auto);
  const auto = items.filter((i) => i.auto);
  // 표(네 칸)냐 쌓기냐는 창 폭(md:)이 아니라 이 목록의 실제 폭으로 고른다(Witems 셸 안은 본문이 창보다 좁다) — 동작 순서와 같은 기준 폭
  const [ref, width] = useWidth();
  const wide = width === 0 || width >= STEPS_WIDE_WIDTH;
  // 넓은 폭: 행 전체가 한 격자(subgrid)라 칸 폭이 모든 행의 글 길이를 따른다 — 값·형식·기본값은 글만큼(각각 14·16·8rem 까지 — 하위 값을 펴도 칸이 크게 움직이지 않게), 규칙은 남는 폭(최소 10rem — 좁은 폭에서 네 칸 높이 합이 가장 낮은 값)
  const span = wide ? "col-span-full grid grid-cols-subgrid" : "";
  const cell = "grid grid-cols-1 gap-x-4 gap-y-1 px-2 py-1";
  const row = (it: HeroItem, id: string, sub: boolean, count: number, expanded: boolean) => (
    <button type="button" aria-expanded={expanded} onClick={() => toggle(id)} className={cn(rowButton, cell, span, "border-b border-line-subtle text-sm", open === id && "bg-canvas-subtle")}>
      <span className={cn("flex min-w-0 items-baseline", sub && "pl-4")}>
        <Caret open={expanded} />
        <span className="min-w-0">
          <span className={cn("text-fg", sub ? "font-medium" : "font-semibold")}>{it.label}</span>
          {it.optional ? <span className="ml-1 border border-line px-1 text-xs text-fg-muted">{t("ask.hero.optional")}</span> : null}
          {it.ref ? <span className="ml-1 border border-dashed border-line px-1 text-xs text-fg-muted">{t("ask.hero.from_code")}</span> : null}
          {count > 0 ? <span className="ml-2 border border-line px-1 text-xs text-fg-muted">{t("ask.hero.children", { count })}</span> : null}
          {/* 보내는 이름은 업무 이름 아래 줄 — 이름 뒤에 붙여 두면 값 칸(fit-content)이 모자랄 때 낱말 중간에서 꺾인다(감사 N-01) */}
          {it.key && !sameName(it.key, it.label) ? <code data-field-key="" className="block break-keep [overflow-wrap:anywhere] font-mono text-xs text-fg-muted">{it.key}</code> : null}
        </span>
      </span>
      <span className={cn("min-w-0 break-words text-fg-secondary", !wide && "pl-4")}>{it.detail}</span>
      <span className={cn("min-w-0 break-words text-fg-secondary", !wide && "pl-4")}>{it.default}</span>
      <span className={cn("min-w-0 break-words text-fg-secondary", wide ? "text-sm" : "pl-4 text-xs")}>{it.rule}</span>
    </button>
  );
  const box = (it: HeroItem) => <div className={cn(claimsBox, wide && "col-span-full")}>{renderClaims(it.claims, t("ask.hero.claims", { label: it.label }), it.ref ? [it.ref] : undefined)}</div>;
  return (
    <div ref={ref} role="list" data-layout={wide ? "wide" : "narrow"} className={cn("min-w-0", wide ? "grid grid-cols-[fit-content(14rem)_fit-content(16rem)_fit-content(8rem)_minmax(10rem,1fr)]" : "flex flex-col")}>
      <div aria-hidden="true" className={cn(cell, span, !wide && "hidden", "border-b border-line text-xs text-fg-muted")}>
        <span className="pl-4">{t("ask.hero.col.value")}</span><span>{t("ask.hero.col.format")}</span><span>{t("ask.hero.col.default")}</span><span>{t("ask.hero.col.rule")}</span>
      </div>
      {fieldRows(people).map(({ it, i, children }) => {
        const id = `f${i}`;
        const childOpen = children.some((c) => open === `f${c.i}`);
        const expanded = open === id || childOpen;
        return (
          <div role="listitem" key={id} className={cn("min-w-0", span)}>
            {row(it, id, false, children.length, open === id)}
            {open === id ? box(it) : null}
            {expanded ? children.map((c) => (
              <div key={`f${c.i}`} className={cn("min-w-0", span)}>
                {row(c.it, `f${c.i}`, true, 0, open === `f${c.i}`)}
                {open === `f${c.i}` ? box(c.it) : null}
              </div>
            )) : null}
          </div>
        );
      })}
      {auto.length > 0 ? (
        <div role="listitem" className={cn("min-w-0", wide && "col-span-full")}>
          {/* 격자: ▸ 칸 | 글 칸 — 좁아서 줄이 꺾여도 보조 줄이 ▸ 아래(왼쪽 끝)로 내려가지 않고 글 칸 안에서 꺾인다 */}
          <button type="button" aria-expanded={open === "auto"} onClick={() => toggle("auto")} className={cn(rowButton, "grid grid-cols-[1rem_minmax(0,1fr)] items-baseline border-b border-line-subtle px-2 py-1 text-sm text-fg-secondary")}>
            <Caret open={open === "auto"} />
            <span data-auto-body="" className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
              <span className="font-medium">{t("ask.hero.auto", { count: auto.length })}</span>
              {auto.map((it) => <span key={it.label} className="text-xs">{it.label}{it.key ? <code className="ml-1 font-mono text-fg-muted">{it.key}</code> : null}{it.detail ? ` — ${it.detail}` : ""}</span>)}
            </span>
          </button>
          {open === "auto" ? <div className={claimsBox}>{renderClaims([...new Set(auto.flatMap((i) => i.claims))], t("ask.hero.auto", { count: auto.length }))}</div> : null}
        </div>
      ) : null}
    </div>
  );
}

function LayerTag({ layer }: { layer?: string }) {
  const t = useT();
  if (!layer || !LAYER[layer]) { return null; }
  return (
    <span className={cn("shrink-0 border px-1 text-xs", layer === "api" ? "border-accent text-accent-text" : layer === "data" ? "border-accent bg-accent-subtle text-accent-text" : "border-line text-fg-muted")}>
      {t(LAYER[layer]!)}
    </span>
  );
}

/** 동작 단계 행을 세 칸(번호 · 무슨 일 · 층과 코드 이름)으로 둘 최소 칸 폭(px) — 이보다 좁으면 층과 코드 이름이 무슨 일 아래로. 창 폭이 아니라 칸 실제 폭으로 고른다. */
export const STEPS_WIDE_WIDTH = 560;

/**
 * 동작 단계: 펼침 표시(받치는 문장이 있는 행만 ▸, 없는 행은 같은 폭의 빈 칸) · 번호 · 무슨 일 · 한 줄 요지 · 층과 코드 이름
 * (위 쓰는 곳 표에 이미 있는 코드 이름(known)은 빼고). 받치는 문장이 없는 행은 펴지 않는다.
 */
function StepsBlock({ items, renderClaims, known, alts }: { items: HeroItem[]; renderClaims: RenderClaims; known?: ReadonlySet<string>; alts?: AltScreen[] }) {
  const t = useT();
  const [open, toggle] = useOpen();
  const [ref, width] = useWidth();
  const wide = width === 0 || width >= STEPS_WIDE_WIDTH;
  // 다른 입력 화면은 첫 화면 단계에 「또는」 한 줄로
  const altAt = alts && alts.length > 0 ? items.findIndex((it) => it.layer === "screen") : -1;
  return (
    <ol ref={ref} data-layout={wide ? "wide" : "narrow"} className="flex min-w-0 flex-col">
      {items.map((it, i) => {
        const id = `s${i}`;
        const on = open === id;
        const can = it.claims.length > 0;
        const key = it.key && !known?.has(it.key) ? it.key : undefined;
        const body = (
          <>
            {can ? <Caret open={on} /> : <span aria-hidden="true" className="inline-block w-4 shrink-0" />}
            <span className={cn("flex size-6 items-center justify-center border text-xs", on ? "border-accent text-accent-text" : "border-line text-fg-muted")}>{i + 1}</span>
            <span className="min-w-0">
              <span className="block text-sm font-semibold text-fg">{it.label}</span>
              {it.detail ? <span className="block break-words text-sm text-fg-secondary">{it.detail}</span> : null}
              {i === altAt ? <AltLine alts={alts!} /> : null}
            </span>
            <span className={cn("flex min-w-0 flex-wrap items-baseline gap-2", wide ? "justify-end" : "col-start-3")}>
              <LayerTag layer={it.layer} />
              {key ? <code className="break-keep [overflow-wrap:anywhere] font-mono text-xs text-fg-muted">{key}</code> : null}
            </span>
          </>
        );
        const row = cn("grid items-baseline gap-x-2 gap-y-0 border-b border-line-subtle px-2 py-1", wide ? "grid-cols-[1rem_1.5rem_minmax(0,1fr)_auto]" : "grid-cols-[1rem_1.5rem_minmax(0,1fr)]");
        return (
          <li key={id} className="min-w-0">
            {can ? (
              <button type="button" aria-expanded={on} onClick={() => toggle(id)} className={cn(rowButton, row, on && "bg-canvas-subtle")}>{body}</button>
            ) : <div className={row}>{body}</div>}
            {on ? <div className={claimsBox}>{renderClaims(it.claims, t("ask.hero.claims", { label: it.label }))}</div> : null}
          </li>
        );
      })}
    </ol>
  );
}

export interface CheckGroup { name: string; items: Array<{ it: HeroItem; i: number }> }
/** 한 단에 담기는 묶음 조각: 묶음 이름 · 그 단에 든 행 · 앞 단에서 이어졌는지(머리를 다시 쓴다). */
export interface CheckPiece { name: string; items: Array<{ it: HeroItem; i: number }>; cont: boolean }

/** 막히는 조건을 묶음(어디서 막히는지)마다 모은다 — 처음 나온 순서대로. */
export function checkGroups(items: HeroItem[]): CheckGroup[] {
  const groups: CheckGroup[] = [];
  items.forEach((it, i) => {
    const name = it.group || "";
    const g = groups.find((x) => x.name === name) ?? groups[groups.push({ name, items: [] }) - 1]!;
    g.items.push({ it, i });
  });
  return groups;
}

/** 묶음 머리 한 줄의 높이(행 하나 = 1). 단 높이를 고를 때 쓴다. */
const HEAD_W = 0.5;
/** 묶음 안에서 끊는 값(행 수로) — 이만큼보다 더 고르게 될 때만 끊는다. */
const MID_COST = 1;
/** 막힘 블록 한 단의 최소 폭(px, 15rem). */
const CHECK_COL = 240;

/**
 * 묶음을 cols 단에 나눠 담는다: 순서는 그대로, 단마다 행 수(+머리)의 합이 비슷하게.
 * 묶음은 통째로 담는다 — 한 묶음이 단 하나의 몫(전체/단 수)보다 커서 통째로는 고르게 안 될 때만 그 묶음 안에서 끊고, 이어지는 단에 머리를 다시 쓴다.
 * 행의 수만 보고 나누므로(펼침 상태는 보지 않는다) 행을 펼쳐도 다른 행이 다른 단으로 옮겨 가지 않는다.
 */
export function splitChecks(groups: CheckGroup[], cols: number, size?: { row: (i: number) => number; head: number }): CheckPiece[][] {
  const rowW = size?.row ?? (() => 1);
  const headW = size?.head ?? HEAD_W;
  const midCost = size ? size.head + MID_COST * 8 : MID_COST;
  const rows = groups.flatMap((g, gi) => g.items.map((x, k) => ({ g: gi, k, x })));
  const n = rows.length;
  if (cols <= 1 || groups.length === 0 || n === 0) {
    return [groups.map((g) => ({ name: g.name, items: g.items, cont: false }))];
  }
  const total = groups.reduce((sum, g) => sum + g.items.reduce((w, x) => w + rowW(x.i), 0) + (g.name ? headW : 0), 0);
  const share = total / cols;
  // 끊을 수 있는 자리: 묶음 경계, 또는 몫보다 크거나 네 행 이상인 묶음의 행 사이(끊는 값이 붙어 고르게 될 때만 실제로 끊긴다)
  const big = new Set(groups.map((g, gi) => (g.items.length >= 4 || g.items.reduce((w, x) => w + rowW(x.i), 0) + headW > share ? gi : -1)).filter((gi) => gi >= 0));
  const cuts: number[] = [];
  for (let p = 1; p < n; p++) {
    const r = rows[p]!;
    const edge = r.g !== rows[p - 1]!.g;
    // 큰 묶음 안에서 끊을 때도 조각마다 두 행 이상(한 줄만 떨어져 나가지 않게)
    if (edge || (big.has(r.g) && r.k >= 2 && groups[r.g]!.items.length - r.k >= 2)) { cuts.push(p); }
  }
  const weight = (a: number, b: number) => {
    let w = 0;
    for (let p = a; p < b; p++) {
      w += rowW(rows[p]!.x.i);
      if ((p === a || rows[p]!.g !== rows[p - 1]!.g) && groups[rows[p]!.g]!.name) { w += headW; }
    }
    return w;
  };
  const midCut = (p: number) => rows[p]!.g === rows[p - 1]!.g;
  // 단 수가 작고(2~3) 행도 수십 개라 끊는 자리 조합을 다 본다: 가장 높은 단(+묶음 안에서 끊은 값)이 낮은 것
  let best: { score: number; spread: number; at: number[] } | null = null;
  const walk = (start: number, left: number, at: number[]) => {
    if (left === 1) {
      if (start >= n) { return; }
      const all = [...at, n];
      let prev = 0;
      let score = 0;
      let spread = 0;
      for (const b of all) { const w = weight(prev, b); score = Math.max(score, w); spread += w * w; prev = b; }
      const mids = at.filter((p) => midCut(p)).length;
      // 묶음 안에서 끊으면 머리가 한 번 더 들고 묶음이 흩어진다 — 행 하나 넘게 낮아질 때만 끊는다
      score += mids * midCost;
      // 가장 높은 단이 같으면 단 높이가 더 고른 쪽(제곱합이 작은 쪽)
      if (!best || score < best.score - 1e-9 || (Math.abs(score - best.score) < 1e-9 && spread < best.spread - 1e-9)) { best = { score, spread, at }; }
      return;
    }
    for (const c of cuts) { if (c > start) { walk(c, left - 1, [...at, c]); } }
  };
  const want = Math.min(cols, n);
  walk(0, want, []);
  const bounds = [0, ...((best as { at: number[] } | null)?.at ?? []), n];
  const out: CheckPiece[][] = [];
  for (let c = 0; c < bounds.length - 1; c++) {
    const col: CheckPiece[] = [];
    for (let p = bounds[c]!; p < bounds[c + 1]!; p++) {
      const r = rows[p]!;
      const last = col[col.length - 1];
      if (last && p > bounds[c]! && rows[p - 1]!.g === r.g) { last.items.push(r.x); }
      else { col.push({ name: groups[r.g]!.name, items: [r.x], cont: r.k > 0 }); }
    }
    out.push(col);
  }
  return out;
}

/** 막히는 조건: 어디서 막히는지(묶음)마다 한 덩이 — 조건(첫 줄) · 사용자가 보는 것(둘째 줄, 서버 거부 ✕, 화면에서 막힘 ⊘).
 * 넓은 폭에서는 2~3단 격자에 묶음을 통째로 나눠 담는다(splitChecks). 펼친 문장은 누른 행 바로 아래 — 다른 행은 제 단에 그대로. */
function ChecksBlock({ items, renderClaims }: { items: HeroItem[]; renderClaims: RenderClaims }) {
  const t = useT();
  const [open, toggle] = useOpen();
  const groups = checkGroups(items);
  // 단 수는 이 블록이 받은 폭으로(옆 레일 폭이 화면 폭마다 달라 창 폭으로는 못 정한다): 한 단이 15rem 이상 되는 만큼, 묶음 수까지
  const box = useRef<HTMLDivElement | null>(null);
  const [measureBox, width] = useWidth<HTMLDivElement>();
  const boxRef = useCallback((el: HTMLDivElement | null) => { box.current = el; measureBox(el); }, [measureBox]);
  const cols = fitCols(width, CHECK_COL, 16, Math.min(groups.length, 3));
  // 행 높이는 그린 뒤 잰다(조건·메시지 글 길이에 따라 두세 줄) — 행 버튼만 재므로 펼친 문장은 나누기에 들지 않는다
  const [size, setSize] = useState<{ cols: number; key: string; row: Record<number, number>; head: number } | null>(null);
  useLayoutEffect(() => {
    const el = box.current;
    if (!el || cols < 2) { return undefined; }
    const measure = () => {
      const row: Record<number, number> = {};
      el.querySelectorAll<HTMLElement>("[data-check-row]").forEach((b) => { row[Number(b.dataset.checkRow)] = b.offsetHeight; });
      const head = el.querySelector<HTMLElement>("h4")?.offsetHeight ?? 0;
      const key = Object.values(row).join(",");
      setSize((v) => (v && v.cols === cols && v.key === key ? v : { cols, key, row, head }));
    };
    measure();
    // 폭이 바뀌면(창 크기) 글 줄 수가 바뀐다 — 다시 잰다
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    ro?.observe(el);
    return () => ro?.disconnect();
  }, [cols, items]);
  const measured = size && size.cols === cols ? { row: (i: number) => size.row[i] ?? 0, head: size.head } : undefined;
  const columns = splitChecks(groups, cols, measured);
  return (
    <div ref={boxRef} className={cn("grid min-w-0 grid-cols-1 items-start gap-x-4", columns.length === 2 && "grid-cols-2", columns.length === 3 && "grid-cols-3")}>
      {columns.map((col, ci) => (
        <div key={ci} className="flex min-w-0 flex-col gap-2">
          {col.map((g) => (
            <section key={`${g.name}-${g.items[0]!.i}`} aria-label={g.name || t("ask.hero.face.checks")} className="flex min-w-0 flex-col">
              {g.name ? (
                <h4 className={cn("flex min-w-0 items-baseline gap-2 border-b border-line-subtle px-2 py-1", REPORT_SUBHEAD_TEXT)}>
                  {g.name}
                  <span className="font-normal text-fg-muted tabular-nums">{g.cont ? t("ask.hero.checks_cont") : groups.find((x) => x.name === g.name)!.items.length}</span>
                </h4>
              ) : null}
              {g.items.map(({ it, i }) => {
                const id = `c${i}`;
                const on = open === id;
                return (
                  <div key={id} className="min-w-0">
                    <button type="button" data-check-row={i} aria-expanded={on} onClick={() => toggle(id)}
                      className={cn(rowButton, "flex flex-col border-b border-line-subtle px-2 py-1 text-sm", on && "bg-canvas-subtle")}>
                      <span className="block text-fg"><Caret open={on} />{it.label}</span>
                      {it.detail ? (
                        <span className="block pl-4 text-fg-secondary">
                          <span aria-hidden="true" className={it.layer === "screen" ? "text-fg-muted" : "text-danger"}>{it.layer === "screen" ? "⊘ " : "✕ "}</span>{it.detail}
                        </span>
                      ) : null}
                    </button>
                    {on ? <div className={cn(claimsBox, "pl-6")}>{renderClaims(it.claims, t("ask.hero.claims", { label: it.label }))}</div> : null}
                  </div>
                );
              })}
            </section>
          ))}
        </div>
      ))}
    </div>
  );
}

function PeopleBlock({ items, renderClaims }: { items: HeroItem[]; renderClaims: RenderClaims }) {
  const t = useT();
  const [open, toggle] = useOpen();
  return (
    <ul className="flex min-w-0 flex-col">
      {items.map((it, i) => {
        const id = `p${i}`;
        const on = open === id;
        return (
          <li key={id}>
            <button type="button" aria-expanded={on} onClick={() => toggle(id)} className={cn(rowButton, "flex flex-wrap items-baseline gap-x-3 border-b border-line-subtle px-2 py-2 text-sm")}>
              <span className="font-semibold text-fg"><Caret open={on} />{it.label}</span>
              {it.detail ? <span className="text-fg-secondary">{it.detail}</span> : null}
            </button>
            {on ? <div className={claimsBox}>{renderClaims(it.claims, t("ask.hero.claims", { label: it.label }))}</div> : null}
          </li>
        );
      })}
    </ul>
  );
}

/** 주인공 블록: 제목(종류 · 행 수) + 종류에 맞는 블록. */
export function HeroView({ hero, renderClaims }: { hero: Hero; renderClaims: RenderClaims }) {
  const t = useT();
  // 칸 제목은 이름만, 개수는 제목 뒤 흐린 숫자(변경 영향 칸과 같은 방식) — aria-label 도 이름만
  const title = t(TITLE[hero.kind]);
  const props = { items: hero.items, renderClaims };
  return (
    <ReportCard title={title} count={heroCount(hero)} data-hero={hero.kind}>
      {hero.kind === "fields" ? <FieldsBlock {...props} /> : hero.kind === "steps" ? <StepsBlock {...props} /> : hero.kind === "checks" ? <ChecksBlock {...props} /> : <PeopleBlock {...props} />}
    </ReportCard>
  );
}

export interface RailStep { id: string; title: string; layer: "screen" | "api" | "process"; ref?: string }

function fileName(sub?: string): string {
  const file = (sub ?? "").replace(/:\d.*$/, "");
  return file.slice(file.lastIndexOf("/") + 1);
}

/**
 * 동작 순서의 대체 줄(AI 동작 단계가 없는 답): 정적 호출 사슬 pack.flow 에서 표를 뺀 단계 중 답에 나온 것(인용했거나 업무 이름이 붙은 것)과
 * 사슬의 머리(화면·API)만, 호출 순서대로. 이름은 업무 이름이 있으면 그것, 없으면 코드 이름(코드 경로는 위 쓰는 곳 표가 말한다).
 */
export function railPath(flow: PackFlow, claims: AnswerClaim[], names?: Record<string, string>): RailStep[] {
  const cited = new Set(claims.flatMap((c) => (c.evidence ?? []).map((e) => e.ref)));
  const keep = (s: PackFlowStep) => Boolean(s.ref && (cited.has(s.ref) || names?.[s.ref]));
  const steps = focusSteps(flow.steps, keep).filter((s) => s.kind !== "table");
  const seen = new Set<string>();
  const out: RailStep[] = [];
  for (const s of steps) {
    const biz = s.ref ? names?.[s.ref] : undefined;
    const layer: RailStep["layer"] = s.caller || s.kind === "screen" ? "screen" : s.kind === "route" ? "api" : "process";
    const title = biz ?? (s.kind === "screen" || s.kind === "file" ? fileName(s.sub) || s.label : s.label);
    // 같은 이름이 이어지면(라우트와 그 핸들러, 한 함수의 여러 줄) 한 단계로
    if (seen.has(title)) { continue; }
    seen.add(title);
    out.push({ id: s.id, title, layer, ref: s.ref });
  }
  return out;
}

/** 사슬 단계를 동작 단계 행으로: 받치는 문장은 그 단계의 근거를 인용한 답 문장(앞 셋). */
export function railSteps(flow: PackFlow, claims: AnswerClaim[], names?: Record<string, string>): HeroItem[] {
  const numbersOf = (ref?: string) => (ref ? claims.map((c, i) => ((c.evidence ?? []).some((e) => e.ref === ref) ? i + 1 : 0)).filter(Boolean).slice(0, 3) : []);
  return railPath(flow, claims, names).map((s) => ({ label: s.title, layer: s.layer, claims: numbersOf(s.ref) }));
}

/**
 * 동작 순서 하나: AI 가 고른 동작 단계(주인공·다른 면의 steps)가 있으면 그것, 없으면 호출 사슬에서 답에 나온 단계(railSteps).
 * 옛 오른쪽 레일의 「코드 호출 경로」와 「이 답의 다른 면」의 동작 단계를 합친 자리다. 「도표로 보기」는 제목 줄 오른쪽.
 * 코드 이름이 위 쓰는 곳 표에 이미 있으면(known) 다시 쓰지 않는다.
 */
export function AnswerOrder({ items, known, alts, chartOpen, onChart, renderClaims, children }: {
  items: HeroItem[]; known?: ReadonlySet<string>; alts?: AltScreen[]; chartOpen: boolean; onChart?: () => void; renderClaims: RenderClaims;
  /** 열린 도표 — 같은 칸 안, 단계 아래 */
  children?: ReactNode;
}) {
  const t = useT();
  if (items.length === 0) { return null; }
  const title = t("ask.order.title");
  return (
    <ReportCard title={title} data-order="" action={onChart ? (
      <button type="button" aria-expanded={chartOpen} onClick={onChart} className={cn("text-sm text-fg-secondary underline-offset-2 hover:underline", focusRing)}>
        {chartOpen ? t("ask.rail.chart_hide") : t("ask.rail.chart")}
      </button>
    ) : undefined}>
      <StepsBlock items={items} renderClaims={renderClaims} known={known} alts={alts} />
      {children}
    </ReportCard>
  );
}
