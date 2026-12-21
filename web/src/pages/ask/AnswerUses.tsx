import { Fragment, useId, useState } from "react";
import { useWidth } from "@/src/shared/lib/useWidth";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useT, type MessageKey } from "@/src/shared/i18n";
import type { AnswerClaim, Conclusion, PackFlow, PackFlowStep } from "./api";
import { REPORT_SUBHEAD_TEXT, ReportCard } from "@/src/shared/ui/ReportCard";

/**
 * 답 맨 위: 결론 한 문장(AI 가 쓰고 서버가 검증한 것 — 없으면 안 보인다)과 「쓰는 곳」 표(코드 호출 사슬에서 층별로 모은 이름 — AI 문장이 아니다).
 * 쓰는 곳 표는 화면 · 요청 코드 · API · 서버 · 저장 표 · 읽기만 표를 층마다 전부 보인다(많으면 층마다 처음 몇 개 + 「n개 더」).
 * 이름은 업무 이름 먼저(답의 names — AI 가 붙인 이름표), 없으면 파일 이름(확장자 뺌)이나 메서드 이름. 그 아래 작게 코드 이름·경로를 자르지 않고 / 뒤에서 꺾는다.
 * 이름을 누르면 그 코드의 근거 서랍이 열린다.
 */

export type UseKind = "screen" | "entry" | "api" | "server" | "writes" | "reads" | "tables";

/** 쓰는 곳 한 칸: 이름(name — 업무 이름이면 biz, 아니면 파일·메서드·표 이름) · 코드 이름(code, 업무 이름과 다를 때만) · 파일 경로(path) · 근거(ref). */
export interface UseItem { name: string; biz?: boolean; code?: string; path?: string; ref?: string; entries?: string[] }
export interface UseGroup { kind: UseKind; items: UseItem[] }

const KIND: Record<UseKind, MessageKey> = {
  screen: "ask.uses.screen", entry: "ask.uses.entry", api: "ask.uses.api", server: "ask.uses.server",
  writes: "ask.uses.writes", reads: "ask.uses.reads", tables: "ask.uses.tables",
};

/** 층마다 처음에 보이는 수 — 나머지는 「n개 더」(누르면 편다). 표 이름은 짧아 한 줄에 여럿 들어간다. */
export const USE_SHOWN: Record<UseKind, number> = { screen: 3, entry: 3, api: 3, server: 6, writes: 8, reads: 8, tables: 8 };

const COMPONENT = /\.(vue|tsx|jsx|svelte)$/i;

/** 단계의 파일 경로(줄 번호 뺌). */
function pathOf(sub?: string): string {
  return (sub ?? "").replace(/:\d.*$/, "");
}

function fileOf(sub?: string): string {
  const p = pathOf(sub);
  return p.slice(p.lastIndexOf("/") + 1);
}

/** 파일 이름에서 확장자를 뺀 것 — 업무 이름이 없을 때의 이름. */
export function bareFile(file: string): string {
  const dot = file.lastIndexOf(".");
  return dot > 0 ? file.slice(0, dot) : file;
}

/**
 * 호출 사슬(pack.flow)을 층별로: 화면(사슬을 부르는 컴포넌트 파일 + 같은 기능의 다른 입력 화면 flow.screens) · 요청 코드(화면이 부르는 API 호출 파일) ·
 * API(라우트) · 서버(핸들러·함수 — 답이 인용했거나 업무 이름이 붙은 것 먼저, 그다음 사슬 순서) · 저장 표(한 번이라도 쓰는 표) · 읽기만 표(select 만) · 표(무엇을 하는지 모름).
 * 층 안에서 이름마다 한 번. 표는 그 표를 다루는 가장 가까운 위 단계의 근거로 간다. 라우트와 같은 근거의 핸들러는 API 칸이 이미 말하므로 서버에 다시 쓰지 않는다.
 */
export function answerUses(flow: PackFlow, claims: AnswerClaim[], names?: Record<string, string>): UseGroup[] {
  const cited = new Set(claims.flatMap((c) => (c.evidence ?? []).map((e) => e.ref)));
  const byId = new Map(flow.steps.map((s) => [s.id, s]));
  const biz = (ref?: string) => (ref ? names?.[ref]?.trim() || undefined : undefined);
  const refUp = (s: PackFlowStep): string | undefined => {
    for (let p: PackFlowStep | undefined = s; p; p = p.parent ? byId.get(p.parent) : undefined) {
      if (p.ref) { return p.ref; }
    }
    return undefined;
  };
  const groups = new Map<UseKind, UseItem[]>();
  const add = (kind: UseKind, item: UseItem) => {
    const list = groups.get(kind) ?? [];
    if (!list.some((x) => x.name === item.name && x.path === item.path && x.code === item.code)) { list.push(item); }
    groups.set(kind, list);
  };
  const fileItem = (label: string, sub: string | undefined, ref: string | undefined): UseItem => {
    const file = fileOf(sub) || label;
    const name = biz(ref);
    return { name: name ?? bareFile(file), ...(name ? { biz: true } : {}), path: pathOf(sub) || file, ref };
  };

  // 입력 화면 목록에 대표 화면(main)이 있으면 화면 층은 그 목록만(대표 먼저, 화면마다 여는 곳). 없는 옛 답은 사슬의 화면 단계 + 다른 화면
  const listed = (flow.screens ?? []).some((x) => x.main);
  for (const s of flow.steps.filter((x) => x.caller || x.kind === "screen")) {
    const component = COMPONENT.test(fileOf(s.sub) || s.label);
    if (component && listed) { continue; }
    add(component ? "screen" : "entry", fileItem(s.label, s.sub, s.ref));
  }
  for (const s of flow.screens ?? []) {
    const entries = (s.entries ?? []).filter(Boolean);
    add("screen", { ...fileItem(s.label, s.sub, s.ref), ...(entries.length > 0 ? { entries } : {}) });
  }

  const routeRefs = new Set<string>();
  for (const s of flow.steps) {
    if (s.kind !== "route") { continue; }
    if (s.ref) { routeRefs.add(s.ref); }
    const name = biz(s.ref);
    add("api", { name: name ?? s.label, ...(name ? { biz: true } : {}), code: name && name !== s.label ? s.label : undefined, ref: s.ref });
  }

  const fns = flow.steps.filter((s) => (s.kind === "function" || s.kind === "handler") && !(s.kind === "handler" && s.ref && routeRefs.has(s.ref)));
  const onPath = (s: PackFlowStep) => Boolean(s.ref && (cited.has(s.ref) || biz(s.ref)));
  const short = (label: string) => label.slice(label.lastIndexOf(".") + 1) || label;
  for (const s of [...fns.filter((x) => onPath(x)), ...fns.filter((x) => !onPath(x))]) {
    // 업무 이름이 없으면 메서드 이름이 곧 이름 — 클래스까지 든 전체 이름을 아래에 다시 쓰지 않는다(경로가 어디인지 말한다)
    const name = biz(s.ref);
    add("server", { name: name ?? short(s.label), ...(name ? { biz: true } : {}), code: name && name !== s.label ? s.label : undefined, path: pathOf(s.sub) || undefined, ref: s.ref });
  }

  const ops = new Map<string, { set: Set<string>; step: PackFlowStep }>();
  for (const s of flow.steps) {
    if (s.kind !== "table") { continue; }
    const at = ops.get(s.label) ?? { set: new Set<string>(), step: s };
    at.set.add(s.op ?? "");
    // 쓰는 단계가 있으면 그 단계의 근거로 간다
    if (s.op && s.op !== "select" && (at.step.op ?? "select") === "select") { at.step = s; }
    ops.set(s.label, at);
  }
  for (const [name, { set, step }] of ops) {
    const list = [...set];
    const kind: UseKind = list.some((o) => o && o !== "select") ? "writes" : list.includes("select") ? "reads" : "tables";
    add(kind, { name, ref: refUp(step) });
  }
  const order: UseKind[] = ["screen", "entry", "api", "server", "writes", "reads", "tables"];
  return order.filter((k) => (groups.get(k) ?? []).length > 0).map((k) => ({ kind: k, items: bizFirst(k, groups.get(k)!, listed) }));
}

/**
 * 층 안에서 업무 이름이 있는 항목 먼저(그 안·밖의 순서는 그대로). 표 이름은 업무 이름 표시가 없어 그대로.
 * 입력 화면 목록이 있는 화면 층은 대표 화면이 맨 앞 — 그다음부터 업무 이름 먼저.
 */
function bizFirst(kind: UseKind, items: UseItem[], listed: boolean): UseItem[] {
  if (kind === "writes" || kind === "reads" || kind === "tables") { return items; }
  const [head, rest] = kind === "screen" && listed ? [items.slice(0, 1), items.slice(1)] : [[], items];
  return [...head, ...rest.filter((x) => x.biz), ...rest.filter((x) => !x.biz)];
}

/** 경로·코드 이름을 자르지 않고 꺾는다: / 와 . 뒤에만 꺾을 자리(<wbr>)를 둬 글자 중간이 아니라 구분자에서 줄이 바뀐다. */
export function CodePath({ text, className }: { text: string; className?: string }) {
  const parts = text.split(/(?<=[/.])/);
  return (
    <code className={cn("block min-w-0 break-words font-mono text-xs text-fg-muted", className)}>
      {/* 조각 안(하이픈 등)에서는 꺾지 않는다 — 칸보다 긴 조각만 글자에서 꺾인다(가로 넘침 방지) */}
      {parts.map((p, i) => <Fragment key={i}>{p.length <= 32 ? <span className="whitespace-nowrap">{p}</span> : p}{i < parts.length - 1 ? <wbr /> : null}</Fragment>)}
    </code>
  );
}

/**
 * 이름 아래 경로 줄: 업무 이름이 없어 파일 이름으로 대신한 항목은 이름이 이미 파일 이름이라 폴더만(끝 「/」 포함, 폴더가 없으면 줄 없음 — 변경 영향 곳 목록과 같은 규칙).
 * 업무 이름이 붙은 항목과 함수·메서드 항목(이름이 파일 이름이 아님)은 경로 그대로.
 */
export function shownPath(item: UseItem): string | undefined {
  if (!item.path) { return undefined; }
  const cut = item.path.lastIndexOf("/") + 1;
  if (item.biz || bareFile(item.path.slice(cut)) !== item.name) { return item.path; }
  return item.path.slice(0, cut) || undefined;
}

/** 여는 곳 파일들을 이름(확장자 뺌)만 「·」로 — 같은 이름은 한 번. */
export function entryNames(entries: string[]): string {
  return [...new Set(entries.map((e) => bareFile(e.slice(e.lastIndexOf("/") + 1))))].join(" · ");
}

/** 층 이름 칸을 옆에 둘 최소 칸 폭(px) — 이보다 좁으면(폰) 층 이름이 위, 이름들이 아래. */
export const USES_SIDE_WIDTH = 440;

/** 이름 글자: 업무 이름은 글자(text-fg), 업무 이름이 없으면 코드 이름을 font-mono 작은 보조색 글자로(모양으로 구별). 누를 수 있으면 점선 밑줄(덩어리에 마우스를 올리면 실선·강조색). */
function nameText(biz: boolean, link: boolean): string {
  return cn("min-w-0 break-words", biz ? "text-sm font-medium text-fg" : "font-mono text-xs text-fg-secondary",
    link && "underline decoration-fg-muted decoration-dotted underline-offset-2 group-hover:text-accent-text group-hover:decoration-solid");
}

/** 이름 + 그 아래 코드 이름·경로 한 덩어리. 누를 수 있으면 덩어리 전체가 버튼(폰 폭은 그 덩어리가 min-h-touch — 이름만 커져 경로와 떨어지지 않게), 없으면 같은 리듬의 칸. */
function blockClass(touch: boolean): string {
  return cn("group flex w-full min-w-0 flex-col items-start text-left", touch && "min-h-touch justify-center py-1");
}

function UseItemView({ item, onOpen, touch }: { item: UseItem; onOpen: (ref: string) => void; touch: boolean }) {
  const t = useT();
  const id = useId();
  const body = (
    <>
      <span id={`${id}-n`} data-use-name="" className={nameText(Boolean(item.biz), Boolean(item.ref))}>{item.name}</span>
      {item.code || shownPath(item) ? (
        <span id={`${id}-p`} className="flex w-full min-w-0 flex-col">
          {item.code ? <CodePath text={item.code} /> : null}
          {shownPath(item) ? <CodePath text={shownPath(item)!} /> : null}
        </span>
      ) : null}
    </>
  );
  return (
    <li className="flex min-w-0 flex-col">
      {item.ref ? (
        // 버튼 이름은 이름 글자만, 경로는 설명으로(읽기 프로그램이 경로까지 이름으로 읽지 않게)
        <button type="button" aria-labelledby={`${id}-n`} aria-describedby={item.code || shownPath(item) ? `${id}-p` : undefined} onClick={() => onOpen(item.ref!)} className={cn(blockClass(touch), focusRing)}>{body}</button>
      ) : <div className={blockClass(touch)}>{body}</div>}
      {item.entries && item.entries.length > 0 ? (
        // 여는 곳은 파일 이름(확장자 뺌)만 「·」로 한 덩어리 — 전체 경로는 title(경로를 줄마다 쓰면 화면 층이 8~10줄이 된다)
        <p title={item.entries.join("\n")} className="mt-1 min-w-0 break-words text-xs text-fg-secondary">
          {t("ask.uses.opened_from")} <span className="text-fg-muted">{entryNames(item.entries)}</span>
        </p>
      ) : null}
    </li>
  );
}

/** 표 이름: 코드 경로가 없어 한 줄에 여럿(· 없이 띄어). */
function TableItemView({ item, onOpen, touch }: { item: UseItem; onOpen: (ref: string) => void; touch: boolean }) {
  return (
    <li className="min-w-0">
      {item.ref ? (
        <button type="button" onClick={() => onOpen(item.ref!)} className={cn("group text-left", touch && "min-h-touch", focusRing)}><span data-use-name="" className={nameText(true, true)}>{item.name}</span></button>
      ) : <span className={cn("inline-flex items-center", nameText(true, false), touch && "min-h-touch")}>{item.name}</span>}
    </li>
  );
}

function UseGroupView({ group, onOpen, touch }: { group: UseGroup; onOpen: (ref: string) => void; touch: boolean }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const limit = USE_SHOWN[group.kind];
  const shown = all ? group.items : group.items.slice(0, limit);
  const rest = group.items.length - limit;
  const tableKind = group.kind === "writes" || group.kind === "reads" || group.kind === "tables";
  const label = t(KIND[group.kind]);
  return (
    <>
      <dt className={cn("pt-px", REPORT_SUBHEAD_TEXT)}>{label}</dt>
      <dd className="flex min-w-0 flex-col gap-1">
        <ul aria-label={label} className={tableKind ? "flex min-w-0 flex-wrap gap-x-4 gap-y-1" : "grid min-w-0 grid-cols-[repeat(auto-fill,minmax(min(15rem,100%),1fr))] gap-x-6 gap-y-2"}>
          {shown.map((n, i) => (tableKind ? <TableItemView key={i} item={n} onOpen={onOpen} touch={touch} /> : <UseItemView key={i} item={n} onOpen={onOpen} touch={touch} />))}
        </ul>
        {rest > 0 ? (
          <button type="button" aria-expanded={all} onClick={() => setAll((v) => !v)} className={cn("self-start text-xs text-fg-secondary underline-offset-2 hover:underline", touch && "min-h-touch", focusRing)}>
            {all ? t("ask.uses.less") : t("ask.uses.more", { count: rest })}
          </button>
        ) : null}
      </dd>
    </>
  );
}

/** 「쓰는 곳」 표: 층마다 한 줄(층 이름 | 이름들). 칸이 좁으면 층 이름이 위로 쌓인다(칸 실제 폭으로) — 그때 층 이름은 묶음 소제목처럼 아래 옅은 선(왼쪽 열일 때는 선 없음). */
export function UsesTable({ groups, onOpen }: { groups: UseGroup[]; onOpen: (ref: string) => void }) {
  const t = useT();
  const [ref, width] = useWidth();
  if (groups.length === 0) { return null; }
  const side = width === 0 || width >= USES_SIDE_WIDTH;
  return (
    <ReportCard title={t("ask.uses.label")} bodyRef={ref}>
      <dl data-layout={side ? "side" : "stack"} className={cn("grid min-w-0", side ? "grid-cols-[5rem_minmax(0,1fr)] gap-x-4 gap-y-3" : "grid-cols-1 gap-y-1 [&>dd]:mb-3 [&>dt]:border-b [&>dt]:border-line-subtle [&>dt]:py-1")}>
        {groups.map((g) => <UseGroupView key={g.kind} group={g} onOpen={onOpen} touch={!side} />)}
      </dl>
    </ReportCard>
  );
}

/** 결론 한 문장(자르지 않는다 — 다 읽혀야 결론이다). 결론이 없는 답(옛 답·검증에서 빠진 결론)은 아무것도 그리지 않는다. */
export function AnswerSummary({ conclusion }: { conclusion?: Conclusion | null }) {
  const t = useT();
  const text = conclusion?.text?.trim();
  if (!text) { return null; }
  return (
    // 결론은 맨 위 요약 띠 — 칸 머리 없이 왼쪽 굵은 선(중립 fg)으로 다른 칸과 구별. 강조색(accent)은 「고른 것」으로 읽혀 쓰지 않는다(변경 영향 감사 F-01)
    <section aria-label={t("ask.summary.label")} className="flex min-w-0 flex-col gap-1 break-keep border border-line border-l-4 border-l-fg bg-canvas-elevated px-3 py-2">
      <p className="text-base font-semibold leading-7 text-fg">{text}</p>
    </section>
  );
}

/** 쓰는 곳 표에 이미 보이는 코드 이름들(이름 · 코드 이름과 그 메서드 · 경로와 파일 이름) — 동작 순서가 같은 코드 이름을 다시 쓰지 않게. */
export function usedCodeNames(groups: UseGroup[]): Set<string> {
  const out = new Set<string>();
  for (const g of groups) {
    for (const it of g.items) {
      out.add(it.name);
      if (it.code) { out.add(it.code); out.add(it.code.slice(it.code.lastIndexOf(".") + 1)); }
      if (it.path) { const file = it.path.slice(it.path.lastIndexOf("/") + 1); out.add(it.path); out.add(file); out.add(bareFile(file)); }
    }
  }
  return out;
}

/** 대표 화면 말고 같은 요청을 보내는 다른 입력 화면의 이름(업무 이름 먼저) — 동작 순서 첫 화면 단계에 「또는」으로. */
export function otherScreens(flow: PackFlow | null | undefined, names?: Record<string, string>): AltScreen[] {
  return (flow?.screens ?? []).filter((s) => !s.main).map((s) => {
    const biz = s.ref ? names?.[s.ref]?.trim() : undefined;
    return biz ? { name: biz, biz: true } : { name: bareFile(fileOf(s.sub) || s.label) };
  });
}

/** 「또는」 줄의 다른 입력 화면: 업무 이름이 없으면 파일 이름(쓰는 곳과 같은 font-mono 보조색 글자로 그린다). */
export interface AltScreen { name: string; biz?: boolean }
