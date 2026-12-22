import { useState, type ReactNode } from "react";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { REPORT_SUBHEAD_TEXT, ReportCard } from "@/src/shared/ui/ReportCard";
import type { RenderClaims } from "./AnswerHero";
import type { UseGroup } from "./AnswerUses";
import type { AnswerClaim, PackFlow, PathCond, PathLine, PathOmit, PathRead, PathStep, PathWrite } from "./api";

/**
 * 동작 경로(서버가 호출 사슬에서 정적으로 만든 pack.flow.path — AI 문장이 아니다): 누르는 곳(화면) → 거치는 곳(요청 함수 · API · 서버 함수).
 * 단계마다 업무 이름(답의 names — 도표와 같은 이름) · 코드 위치와 그 줄, 그 밑에 그 단계의 검사·거부(분기 줄 → 거부 줄·문구, 가드는 막을 때의 결과)와
 * 저장(표 · 동작 · 칼럼 · 분기) · 읽음(표) · 밖으로 보냄(대상 이름 · 줄). 서버가 덜어 낸 단계가 있으면 머리 건수는 「보이는 수 / 전체」, 끝에 접힌 한 줄 「나머지 n단계」(보인 수 + n = 전체; 펼치면 함수 · 위치, 목록 상한을 넘으면 「외 n」).
 * 위치를 누르면 그 줄을 든 근거 서랍(쓰는 곳 표와 같은 onOpen). 답 문장이 이 단계의 근거를 인용했으면 「답 문장 n」(문장째로 그려지는 수), 칩만 남으면 「근거」로 펼친다.
 */

const KIND: Record<PathStep["kind"], MessageKey> = { press: "ask.path.kind.press", pass: "ask.path.kind.pass" };
const LAYER: Record<PathStep["layer"], MessageKey> = {
  screen: "ask.path.layer.screen", client: "ask.path.layer.client", route: "ask.path.layer.route", function: "ask.path.layer.function",
};
const OP: Record<PathWrite["op"], MessageKey> = { insert: "ask.path.op.insert", update: "ask.path.op.update", delete: "ask.path.op.delete", upsert: "ask.path.op.upsert" };

/** 이 답에 동작 경로가 있는지(옛 답·영향 범위 질문에는 없다). */
export function pathSteps(flow?: PackFlow | null): PathStep[] {
  return flow?.path ?? [];
}

/** 경로에 조건이 하나라도 있는지 — 있으면 AI 「막히는 경우」 블록과 겹친다. */
export function pathHasConds(path: PathStep[]): boolean {
  return path.some((p) => (p.conds ?? []).length > 0);
}

function fileOf(path: string): string {
  return path.slice(path.lastIndexOf("/") + 1);
}

function shortName(label: string): string {
  return label.slice(label.lastIndexOf(".") + 1) || label;
}

/**
 * 쓰는 곳 표에서 동작 경로가 이미 보이는 것을 뺀다: 경로 단계와 같은 근거·같은 파일의 화면·요청 코드, 같은 근거나 같은 이름의 API·서버 함수, 경로가 저장한다고 말한 표.
 * 경로가 읽는다고 말한 표도 뺀다. 경로에 없는 함수·표·다른 화면은 남는다. 빈 층은 빠진다.
 */
export function usesBesidePath(groups: UseGroup[], path: PathStep[]): UseGroup[] {
  if (path.length === 0) { return groups; }
  const refs = new Set(path.map((p) => p.ref).filter(Boolean));
  const files = new Set(path.filter((p) => p.layer === "screen" || p.layer === "client").map((p) => p.loc.path));
  const names = new Set(path.flatMap((p) => [p.title, shortName(p.title)]));
  const tables = new Set(path.flatMap((p) => (p.writes ?? []).map((w) => w.table)));
  const reads = new Set(path.flatMap((p) => (p.reads ?? []).map((r) => r.table)));
  return groups.map((g) => ({
    ...g,
    items: g.items.filter((it) => {
      switch (g.kind) {
        case "screen": case "entry": return !(it.ref && refs.has(it.ref)) && !(it.path && files.has(it.path));
        case "api": case "server": return !(it.ref && refs.has(it.ref)) && !names.has(it.code ?? it.name);
        case "writes": return !tables.has(it.name);
        case "reads": return !reads.has(it.name);
        default: return true;
      }
    }),
  })).filter((g) => g.items.length > 0);
}

/** 단계의 근거(단계·조건·저장·읽음)를 인용한 답 문장 번호(1부터). */
function claimsOf(step: PathStep, claims: AnswerClaim[]): number[] {
  const refs = new Set([step.ref, ...(step.conds ?? []).map((c) => c.ref), ...(step.writes ?? []).map((w) => w.ref), ...(step.reads ?? []).map((r) => r.ref)].filter(Boolean));
  return claims.map((c, i) => ((c.evidence ?? []).some((e) => refs.has(e.ref)) ? i + 1 : 0)).filter(Boolean);
}

/** 코드 위치: 근거가 있으면 누르면 그 서랍, 없으면 글자만. */
function Place({ text, refId, title, onOpen }: { text: string; refId?: string; title?: string; onOpen: (ref: string) => void }) {
  const t = useT();
  const cls = "shrink-0 font-mono text-xs tabular-nums";
  if (!refId) { return <span title={title} className={cn(cls, "text-fg-muted")}>{text}</span>; }
  return (
    <button type="button" title={title} aria-label={t("ask.path.open", { place: title ?? text })} onClick={() => onOpen(refId)}
      className={cn(cls, "text-fg-secondary underline decoration-fg-muted decoration-dotted underline-offset-2 hover:text-accent-text hover:decoration-solid", focusRing)}>
      {text}
    </button>
  );
}

function Code({ text, className }: { text: string; className?: string }) {
  return <code className={cn("min-w-0 break-words [overflow-wrap:anywhere] font-mono text-xs text-fg", className)}>{text}</code>;
}

/** 분기 줄: 줄 번호 · (아닐 때) · 조건 코드. */
function When({ when, path, refId, onOpen }: { when?: PathLine; path: string; refId?: string; onOpen: (ref: string) => void }) {
  const t = useT();
  if (!when) { return <span className="text-xs text-fg-muted">{t("ask.path.always")}</span>; }
  return (
    <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
      <Place text={`:${when.line}`} title={`${path}:${when.line}`} refId={refId} onOpen={onOpen} />
      {when.not ? <span className="shrink-0 border border-line px-1 text-xs text-fg-muted">{t("ask.path.not")}</span> : null}
      <Code text={when.code} />
    </span>
  );
}

/** 조건 없는(when 없는) 연속 항목은 한 묶음으로 — 라벨을 한 번만 단다. */
export function condGroups(conds: PathCond[]): PathCond[][] {
  const out: PathCond[][] = [];
  for (const c of conds) {
    const last = out[out.length - 1];
    if (!c.when && last && !last[0].when) { last.push(c); } else { out.push([c]); }
  }
  return out;
}

function ThenRow({ cond, path, onOpen }: { cond: PathCond; path: string; onOpen: (ref: string) => void }) {
  const refuse = cond.kind !== "branch";
  return (
    <>
      <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 pl-4">
        <span aria-hidden="true" className={refuse ? "text-danger" : "text-fg-muted"}>{refuse ? "✕" : "→"}</span>
        <Place text={`:${cond.then.line}`} title={`${path}:${cond.then.line}`} refId={cond.ref} onOpen={onOpen} />
        {cond.message ? <span className="min-w-0 break-words text-sm text-fg">{cond.message}</span> : <Code text={cond.then.code} />}
      </span>
      {cond.message ? <Code text={cond.then.code} className="pl-8 text-fg-muted" /> : null}
    </>
  );
}

function CondRow({ group, path, onOpen }: { group: PathCond[]; path: string; onOpen: (ref: string) => void }) {
  return (
    <li className="flex min-w-0 flex-col gap-1 border-b border-line-subtle py-1 last:border-b-0">
      <When when={group[0].when} path={path} refId={group[0].ref} onOpen={onOpen} />
      {group.map((c, i) => <ThenRow key={i} cond={c} path={path} onOpen={onOpen} />)}
    </li>
  );
}

function WriteRow({ write, path, onOpen }: { write: PathWrite; path: string; onOpen: (ref: string) => void }) {
  const t = useT();
  const cols = write.columns ?? [];
  return (
    <li className="flex min-w-0 flex-col gap-1 border-b border-line-subtle py-1 last:border-b-0">
      <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
        {write.line ? <Place text={`:${write.line}`} title={`${path}:${write.line}`} refId={write.ref} onOpen={onOpen} /> : null}
        <span className="text-sm font-medium text-fg">{write.table}</span>
        {write.name ? <code className="font-mono text-xs text-fg-muted">{write.name}</code> : null}
        <span className="shrink-0 border border-accent bg-accent-subtle px-1 text-xs text-accent-text">{t(OP[write.op] ?? OP.update)}</span>
      </span>
      {cols.length > 0 ? <Code text={cols.join(", ")} className="pl-4 text-fg-secondary" /> : null}
      {write.when ? <span className="pl-4"><When when={write.when} path={path} refId={write.ref} onOpen={onOpen} /></span> : null}
    </li>
  );
}

function ReadRow({ read, path, onOpen }: { read: PathRead; path: string; onOpen: (ref: string) => void }) {
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2 border-b border-line-subtle py-1 last:border-b-0">
      {read.line ? <Place text={`:${read.line}`} title={`${path}:${read.line}`} refId={read.ref} onOpen={onOpen} /> : null}
      <span className="text-sm font-medium text-fg">{read.table}</span>
      {read.name ? <code className="font-mono text-xs text-fg-muted">{read.name}</code> : null}
    </li>
  );
}

/** 업무 이름이 제목·함수와 띄어쓰기만 다른 같은 글자인지(그러면 두 줄 연달아 같은 말이라 그리지 않는다). */
function sameWords(biz: string, step: PathStep): boolean {
  const squash = (v: string) => v.replace(/\s+/g, "");
  const b = squash(biz);
  return [step.title, shortName(step.title), step.func ?? ""].some((v) => v !== "" && squash(v) === b);
}

function SendRow({ send, path, refId, onOpen }: { send: PathLine; path: string; refId?: string; onOpen: (ref: string) => void }) {
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2 border-b border-line-subtle py-1 last:border-b-0">
      <Place text={`:${send.line}`} title={`${path}:${send.line}`} refId={refId} onOpen={onOpen} />
      {send.to ? <span className="min-w-0 break-words text-sm font-medium text-fg">{send.to}</span> : null}
      <Code text={send.code} className={send.to ? "text-fg-muted" : undefined} />
    </li>
  );
}

/** 단계 밑 한 구역(검사·거부 · 저장 · 읽음 · 밖으로 보냄): 머리글과 건수, 목록. */
function Section({ label, title, count, children, after }: { label: string; title: string; count: number; children: ReactNode; after?: ReactNode }) {
  return (
    <section aria-label={`${label} · ${title}`} className="ml-8 flex min-w-0 flex-col">
      <h4 className={REPORT_SUBHEAD_TEXT}>{label}<span className="ml-2 font-normal text-fg-muted tabular-nums">{count}</span></h4>
      <ul className="flex min-w-0 flex-col">{children}</ul>
      {after}
    </section>
  );
}

function StepRow({ step, number, claims, lead, names, renderClaims, onOpen }: {
  step: PathStep; number: number; claims: AnswerClaim[]; lead: boolean; names?: Record<string, string>; renderClaims?: RenderClaims; onOpen: (ref: string) => void;
}) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const conds = step.conds ?? [];
  const writes = step.writes ?? [];
  const reads = step.reads ?? [];
  const sends = step.sends ?? [];
  const cited = renderClaims ? claimsOf(step, claims) : [];
  // 펼친 자리에 문장째로 그려지는 수(위 설명에 이미 있는 답 문장은 근거 칩만 — renderClaims 와 같은 규칙)
  const sentences = cited.filter((n) => !(lead && claims[n - 1]?.role === "answer")).length;
  const toggle = sentences > 0 ? `${t("ask.path.claims")} ${sentences}` : t("ask.path.evidence");
  const named = step.ref ? names?.[step.ref]?.trim() : undefined;
  const biz = named && !sameWords(named, step) ? named : undefined;
  const place = step.loc.line ? `${step.loc.path}:${step.loc.line}` : step.loc.path;
  return (
    <li data-path-step={step.layer} className="flex min-w-0 flex-col gap-2 border-b border-line-subtle py-2 last:border-b-0">
      <div className="grid min-w-0 grid-cols-[1.5rem_minmax(0,1fr)] items-baseline gap-x-2">
        <span className="flex size-6 items-center justify-center border border-line text-xs text-fg-muted">{number}</span>
        <div className="flex min-w-0 flex-col gap-1">
          <span className="flex min-w-0 flex-wrap items-baseline gap-x-2 gap-y-1">
            <span className={cn("shrink-0 border px-1 text-xs", step.kind === "press" ? "border-accent text-accent-text" : "border-line text-fg-muted")}>{t(KIND[step.kind])}</span>
            <span className="shrink-0 text-xs text-fg-secondary">{t(LAYER[step.layer])}</span>
            <span className={cn("min-w-0 break-words text-sm font-semibold text-fg", step.layer !== "route" && "font-mono")}>{step.title}</span>
            {step.func ? <code className="font-mono text-xs text-fg-secondary">{step.func}</code> : null}
          </span>
          {biz ? <span data-path-name="" className="min-w-0 break-words text-sm text-fg">{biz}</span> : null}
          <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
            <Place text={step.loc.line ? `${fileOf(step.loc.path)}:${step.loc.line}` : fileOf(step.loc.path)} title={`${step.loc.source}/${place}`} refId={step.ref} onOpen={onOpen} />
            {step.code ? <Code text={step.code} className="text-fg-secondary" /> : null}
          </span>
          {cited.length > 0 ? (
            <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)} className={cn("self-start text-xs text-fg-secondary underline-offset-2 hover:underline", focusRing)}>
              {open ? "▾" : "▸"} {toggle}
            </button>
          ) : null}
        </div>
      </div>
      {open && renderClaims ? <div className="border-l-2 border-line-subtle pl-3 ml-8">{renderClaims(cited, `${toggle} · ${step.title}`)}</div> : null}
      {conds.length > 0 ? (
        <Section label={t("ask.path.conds")} title={step.title} count={conds.length + (step.more ?? 0)}
          after={step.more ? <p className="text-xs text-fg-muted">{t("ask.path.more", { count: step.more })}</p> : undefined}>
          {condGroups(conds).map((g, i) => <CondRow key={i} group={g} path={step.loc.path} onOpen={onOpen} />)}
        </Section>
      ) : null}
      {writes.length > 0 ? (
        <Section label={t("ask.path.writes")} title={step.title} count={writes.length}>
          {writes.map((w, i) => <WriteRow key={i} write={w} path={step.loc.path} onOpen={onOpen} />)}
        </Section>
      ) : null}
      {reads.length > 0 ? (
        <Section label={t("ask.path.reads")} title={step.title} count={reads.length}>
          {reads.map((r, i) => <ReadRow key={i} read={r} path={step.loc.path} onOpen={onOpen} />)}
        </Section>
      ) : null}
      {sends.length > 0 ? (
        <Section label={t("ask.path.sends")} title={step.title} count={sends.length}>
          {sends.map((l, i) => <SendRow key={i} send={l} path={step.loc.path} refId={step.ref} onOpen={onOpen} />)}
        </Section>
      ) : null}
    </li>
  );
}

/** 경로 끝 접힌 한 줄: 그리지 않은 단계 hidden 개 — 펼치면 함수 이름과 위치(근거 서랍), 목록에 없는 수는 「외 n」. */
function OmittedRow({ omitted, hidden, onOpen }: { omitted: PathOmit[]; hidden: number; onOpen: (ref: string) => void }) {
  const t = useT();
  const [open, setOpen] = useState(false);
  const label = t("ask.path.omitted", { count: hidden });
  const rest = hidden - omitted.length;
  return (
    <div data-path-omitted="" className="flex min-w-0 flex-col gap-1 py-2">
      <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)} className={cn("self-start text-xs text-fg-secondary underline-offset-2 hover:underline", focusRing)}>
        {open ? "▾" : "▸"} {label}
      </button>
      {open ? (
        <ul aria-label={label} className="ml-8 flex min-w-0 flex-col">
          {omitted.map((o, i) => (
            <li key={i} className="flex min-w-0 flex-wrap items-baseline gap-x-2 border-b border-line-subtle py-1 last:border-b-0">
              <code className="min-w-0 break-words font-mono text-sm text-fg">{o.func}</code>
              <Place text={o.loc.line ? `${fileOf(o.loc.path)}:${o.loc.line}` : fileOf(o.loc.path)} title={`${o.loc.source}/${o.loc.path}${o.loc.line ? `:${o.loc.line}` : ""}`} refId={o.ref} onOpen={onOpen} />
            </li>
          ))}
          {rest > 0 ? <li className="py-1 text-xs text-fg-muted">{t("ask.path.omitted_more", { count: rest })}</li> : null}
        </ul>
      ) : null}
    </div>
  );
}

/** 「동작 경로」 칸: 동작 순서 자리(결론 아래). 「도표로 보기」는 칸 머리 오른쪽, 열린 도표는 같은 칸 안 단계 아래(children). */
export function AnswerPath({ path, total, omitted, claims, names, renderClaims, onOpen, chartOpen, onChart, children }: {
  path: PathStep[]; total?: number; omitted?: PathOmit[]; claims: AnswerClaim[]; names?: Record<string, string>; renderClaims?: RenderClaims; onOpen: (ref: string) => void;
  chartOpen: boolean; onChart?: () => void; children?: ReactNode;
}) {
  const t = useT();
  if (path.length === 0) { return null; }
  const lead = claims.some((c) => c.role === "answer");
  const count = total && total > path.length ? t("ask.path.total", { shown: path.length, total }) : path.length;
  const hidden = Math.max((total ?? 0) - path.length, omitted?.length ?? 0);
  return (
    <ReportCard title={t("ask.path.title")} count={count} data-path="" action={onChart ? (
      <button type="button" aria-expanded={chartOpen} onClick={onChart} className={cn("text-sm text-fg-secondary underline-offset-2 hover:underline", focusRing)}>
        {chartOpen ? t("ask.rail.chart_hide") : t("ask.rail.chart")}
      </button>
    ) : undefined}>
      <ol aria-label={t("ask.path.title")} className="flex min-w-0 flex-col">
        {path.map((p, i) => <StepRow key={`${p.step ?? p.layer}-${i}`} step={p} number={i + 1} claims={claims} lead={lead} names={names} renderClaims={renderClaims} onOpen={onOpen} />)}
      </ol>
      {omitted && omitted.length > 0 ? <OmittedRow omitted={omitted} hidden={hidden} onOpen={onOpen} /> : null}
      {children}
    </ReportCard>
  );
}
