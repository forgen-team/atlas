import { useEffect, useMemo, useRef, useState, type FormEvent, type ReactNode } from "react";
import { Button, ErrorState, InlineMessage, ListSkeleton, TextField } from "@forgen-team/ui";
import { useParams } from "react-router-dom";
import { useImpactRun, type ImpactGraph, type ImpactNode } from "@/src/pages/code/impact/api";
import { CollectorProgress } from "@/src/pages/today/CollectProgress";
import { ApiError, describeError } from "@/src/shared/api/client";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { formatTime } from "@/src/shared/lib/format";
import { fitCols, useWidth } from "@/src/shared/lib/useWidth";
import { notify } from "@/src/shared/lib/notice";
import { usePageActions, useScreenTitle } from "@/src/shared/lib/screen-chrome";
import { CoverageBar } from "@/src/shared/ui/CoverageBar";
import { Fold } from "@/src/shared/ui/Fold";
import { InlineText } from "@/src/pages/ask/TurnView";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { useFeatures } from "@/src/pages/features/api";
import { retryable, useAsk, useAskThread, useRetryTurn, working, type AnswerSection, type AskAnswer, type AskTurn, type MacStage, type NoAIReason, type Place } from "./api";
import { ByFeature } from "./ByFeature";
import { FlowAnswer, firstSentence } from "./FlowMap";
import { runHref } from "./ImpactPage";
import { PlacesList, placeName } from "./Places";

/**
 * 차례 맨 위 줄: 분석한 대상과 본 코드를 칸 폭이 되면 2칸으로(한 칸 최소 TOP_COL), 펼친 쪽은 한 줄을 다 쓴다(Fold 의 data-open).
 * 칸 수는 창 폭(md:)이 아니라 이 줄의 실제 폭으로 — Witems 셸 안은 창이 넓어도 본문이 좁아 옆으로 붙이면 본 코드가 세 줄로 꺾인다.
 */
const TOP_COL = 300;
const topGrid = (cols: number) => cn("grid min-w-0 flex-1 basis-64 gap-x-6 [&>[data-open]]:col-span-full", cols === 2 ? "grid-cols-2" : "grid-cols-1");
/** 요점 표: 이름 칸을 옆에 둘 최소 폭(좁으면 이름 아래 값) */
const GIST_SIDE_MIN = 400;
/** 옛 답의 영역 이름 칸(10rem)을 문장 옆에 둘 최소 폭(좁으면 영역 이름 아래 문장) */
const AREA_SIDE_MIN = 560;

const LINK = cn("inline-flex min-h-touch items-center text-sm text-accent-text underline-offset-2 hover:underline", focusRing);

// 문장 종류는 색으로 꾸미지 않는다(policy/10 §1: 강조색·초록·노랑은 상태 뜻에만)
const SECTIONS: Array<{ id: AnswerSection; title: MessageKey }> = [
  { id: "decide", title: "impact.answer.decide" },
  { id: "impact", title: "impact.answer.impact" },
  { id: "risk", title: "impact.answer.risk" },
  { id: "test", title: "impact.answer.test" },
  { id: "people", title: "impact.answer.people" },
];

/** 맥 단계 `받음 → 분석 → 올림 → 답 쓰기` 에서 지금 칸. */
const MAC_AT: Partial<Record<MacStage, number>> = { requested: 0, received: 1, analyze: 1, upload: 2, done: 3 };

/** 진행 단계 한 줄: 질문에서 찾기 → 영향 분석 → 답 쓰기(붙인 대상이면 찾기 없음), 맥이면 맥 단계. */
function Progress({ turn }: { turn: AskTurn }) {
  const t = useT();
  if (turn.state === "mac") {
    const stage = turn.mac?.stage ?? "requested";
    return (
      <div className="flex flex-col gap-1">
        <CollectorProgress stages={[t("impact.request.received"), t("impact.request.analyze"), t("impact.request.upload"), t("impact.step.answer")]} current={MAC_AT[stage] ?? 0} />
        {stage === "requested" ? <p className="text-xs text-fg-secondary">{turn.mac?.recent === false ? t("impact.request.old_mac") : t("impact.request.waiting")}</p> : null}
      </div>
    );
  }
  const steps: Array<{ state: AskTurn["state"]; label: string }> = [
    ...(turn.attach ? [] : [{ state: "finding" as const, label: t("impact.step.find") }]),
    { state: "analyzing", label: t("impact.step.analyze") },
    { state: "answering", label: t("impact.step.answer") },
  ];
  return <CollectorProgress stages={steps.map((s) => s.label)} current={Math.max(0, steps.findIndex((s) => s.state === turn.state))} />;
}

/** 분석한 대상: 업무 이름(기능) 먼저, 코드 이름은 보조 줄. 질문에서 찾은 대상은 ✕ 로 빼고 다시 분석한다(직접 추가는 없다). */
function Targets({ turn, canRemove, onRemove }: { turn: AskTurn; canRemove: boolean; onRemove: (key: string) => void }) {
  const t = useT();
  if (turn.targets.length === 0) { return null; }
  const title = turn.found ? t("impact.targets.found") : t("impact.targets.title");
  const removable = canRemove && turn.targets.length > 1;
  // 대상이 많고 분석이 끝났으면 한 줄로 접는다 — 답(지도)이 첫 화면에 오게
  const folded = turn.targets.length > 2 && turn.state === "done";
  return (
    <TargetsFrame title={title} folded={folded} count={turn.targets.length} names={targetNames(turn)}>
      <ul aria-label={title} className="flex min-w-0 flex-col border border-line-subtle">
        {turn.targets.map((x) => {
          const name = x.feature ?? codeShort(x.label);
          return (
            <li key={x.key} className="flex min-w-0 items-center gap-2 border-b border-line-subtle px-3 py-1 last:border-b-0">
              <div className="flex min-w-0 flex-1 flex-col py-1">
                <span className="break-words text-sm text-fg">{name}</span>
                <span className="break-all text-xs text-fg-muted">{x.label}</span>
              </div>
              {removable ? (
                <button type="button" onClick={() => onRemove(x.key)} aria-label={t("impact.targets.remove", { name: x.feature ? `${x.feature} ${codeShort(x.label)}` : x.label })}
                  className={cn("inline-flex min-h-touch min-w-touch shrink-0 items-center justify-center text-fg-secondary hover:text-fg", focusRing)}>
                  ✕
                </button>
              ) : null}
            </li>
          );
        })}
      </ul>
    </TargetsFrame>
  );
}

/** 코드 이름의 짧은 꼴: `저장소:경로#심볼` 이면 심볼, 아니면 파일 이름. */
function codeShort(label: string): string {
  const hash = label.lastIndexOf("#");
  if (hash >= 0 && hash < label.length - 1) { return label.slice(hash + 1); }
  return label.split(/[/:]/).pop() || label;
}

/** 차례가 다루는 대상의 업무 이름(겹침 없이). 기능 이름이 있으면 그것만, 없으면 코드의 짧은 이름. */
function targetNames(turn: AskTurn): string[] {
  const features = [...new Set(turn.targets.map((x) => x.feature).filter((f): f is string => Boolean(f)))];
  return features.length > 0 ? features : [...new Set(turn.targets.map((x) => codeShort(x.label)))];
}

function TargetsFrame({ title, folded, count, names, children }: { title: string; folded: boolean; count: number; names: string[]; children: ReactNode }) {
  if (folded) {
    return <Fold title={title} count={count} badge={names.join(" · ")} label={title}>{children}</Fold>;
  }
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-1">
      <h3 className="text-xs font-semibold text-fg-secondary">{title}</h3>
      {children}
    </section>
  );
}

/** AI 를 못 쓴 이유마다 고칠 설정 항목(설정 › AI·외부 전송의 그 자리). */
const FIX: Record<NoAIReason, string> = {
  no_provider: "/settings/ai#ai-provider",
  env_off: "/settings/ai#ai-provider",
  point_off: "/settings/ai#ai-points",
  no_consent: "/settings/ai#ai-consent",
  budget: "/settings/ai#ai-limits",
};

/** 노드의 짧은 이름: 심볼 이름, 없으면 파일 이름. */
function shortName(n: ImpactNode): string {
  if (n.symbol) { return n.symbol.split("#").pop() ?? n.symbol; }
  return n.path.split("/").pop() ?? n.path;
}

/** 앞 몇 개 + "외 n". */
function few(names: string[], more: (count: number) => string, max = 3): string {
  const head = names.slice(0, max).join(", ");
  return names.length > max ? `${head} ${more(names.length - max)}` : head;
}

/** AI 없이도 보이는 결정적 결과의 요점: 영향 곳 수와 상위 몇 곳 · 테스트 없는 곳 · 물어볼 사람 · 걸린 규칙. */
function Gist({ graph }: { graph: ImpactGraph }) {
  const t = useT();
  const [measure, width] = useWidth();
  const more = (count: number) => t("impact.gist.more", { count });
  const byId = new Map([...graph.seeds, ...graph.nodes].map((n) => [n.id, n]));
  const untested = graph.tests.untested.map((id) => byId.get(id)).filter((n): n is ImpactNode => Boolean(n)).map((n) => shortName(n));
  const people = (graph.askPeople ?? []).map((p) => p.displayName);
  const rules = graph.policies.map((p) => p.title);
  const rows: Array<[string, string]> = [
    [t("impact.gist.places", { count: graph.nodes.length }), graph.nodes.length > 0 ? few(graph.nodes.map((n) => shortName(n)), more) : t("impact.gist.none")],
    ...(untested.length > 0 ? [[t("impact.gist.untested", { count: untested.length }), few(untested, more)] as [string, string]] : []),
    ...(people.length > 0 ? [[t("impact.gist.people"), few(people, more)] as [string, string]] : []),
    ...(rules.length > 0 ? [[t("impact.gist.rules"), few(rules, more, 2)] as [string, string]] : []),
  ];
  const title = t("impact.gist.title");
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-1">
      <h3 className="text-xs font-semibold text-fg-secondary">{title}</h3>
      <dl ref={measure} className={cn("grid min-w-0 gap-x-4 gap-y-1 text-sm", width >= GIST_SIDE_MIN ? "grid-cols-[max-content_1fr]" : "grid-cols-1")}>
        {rows.map(([k, v]) => (
          <div key={k} className="contents">
            <dt className="text-fg-secondary">{k}</dt>
            <dd className="min-w-0 break-words text-fg">{v}</dd>
          </div>
        ))}
      </dl>
    </section>
  );
}

/** 짧은 답: 질문에 바로 답하는 업무 말(흐름 위, 첫 화면). 「확인할 문제」가 정할 것을 보이면 첫 문장만. */
function Lead({ answer, short }: { answer: AskAnswer; short: boolean }) {
  const t = useT();
  const all = answer.status === "ok" ? answer.items.filter((x) => x.section === "summary") : [];
  if (all.length === 0) { return null; }
  // 「확인할 문제」에 정할 것이 있으면 그것을 되풀이하는 뒷문장은 뺀다(첫 문장 하나만)
  const items = short ? all.slice(0, 1) : all;
  const title = t("impact.answer.summary");
  return (
    // 결론은 맨 위 요약 띠 — 칸 머리 없이 굵은 왼쪽 본문색 선 + 띄운 면으로 아래 칸들과 구별. 강조색은 「고른 것」 표시라 쓰지 않는다(2026-12-11 감사 F-01)
    <section aria-label={title} className="flex min-w-0 flex-col gap-1 break-keep border border-line border-l-4 border-l-fg bg-canvas-elevated px-3 py-2">
      {items.map((x, i) => (
        // 짧은 답은 아래 문장들의 요약 — 근거 번호는 아래 문장에서 본다
        <p key={i} className="break-words text-base font-semibold leading-7 text-fg">
          <InlineText text={short ? firstSentence(x.text) : x.text} />
        </p>
      ))}
    </section>
  );
}

/** 한 구역의 문장을 업무 영역별로 묶는다(처음 나온 순서, 같은 영역은 한 묶음) — 지도와 같은 묶음으로 읽힌다. */
export function byArea<T extends { area?: string }>(items: T[]): Array<{ area: string; items: T[] }> {
  const out: Array<{ area: string; items: T[] }> = [];
  for (const x of items) {
    const area = x.area?.trim() ?? "";
    const g = out.find((o) => o.area === area);
    if (g) { g.items.push(x); } else { out.push({ area, items: [x] }); }
  }
  return out;
}

/** 영역 이름이 있는 답이면 줄기·가지 흐름으로 보인다(옛 답·영역 없는 답은 아래 구역 목록). */
const hasAreas = (answer: AskAnswer) => answer.status === "ok" && answer.items.some((x) => x.area?.trim());

/**
 * 영역 이름이 없는 답(이름표 전의 옛 답): 영향받는 곳 · 주의할 점 · 확인할 테스트 · 물어볼 사람, 문장마다 '근거 N'(누르면 근거 목록을 펼쳐 보여 줌),
 * 아래 근거 목록. AI 를 못 썼으면 이유 한 줄.
 */
function AnswerView({ answer, onRetry, retry }: { answer: AskAnswer; onRetry?: () => void; retry?: RetryState }) {
  const t = useT();
  const evList = useRef<HTMLOListElement>(null);
  const [evOpen, setEvOpen] = useState(false);
  const [lit, setLit] = useState<number[]>([]);
  const [measure, width] = useWidth();
  const side = width >= AREA_SIDE_MIN;
  // 문장의 '근거 N' 을 누르면 근거 묶음을 펼치고 그 근거로 굴린다
  useEffect(() => {
    if (lit.length > 0) { evList.current?.querySelector("[data-lit]")?.scrollIntoView?.({ block: "nearest", behavior: "smooth" }); }
  }, [lit]);
  if (answer.status !== "ok" && onRetry) {
    return <ErrorState title={t("impact.answer.failed")} description={answer.message || undefined} onRetry={onRetry} busy={retry?.busy} disabled={retry?.disabled} />;
  }
  if (answer.status !== "ok") {
    const fix = answer.reason ? FIX[answer.reason] : undefined;
    return (
      <div className="flex min-w-0 flex-col gap-1">
        <InlineMessage tone={answer.status === "error" ? "danger" : "neutral"}>{answer.message ?? t("impact.answer.none")}</InlineMessage>
        {fix ? <div><AppLink to={fix} className={LINK}>{t("impact.answer.fix")}</AppLink></div> : null}
      </div>
    );
  }
  if (answer.items.length === 0) {
    return <InlineMessage tone="neutral">{t("impact.answer.empty")}</InlineMessage>;
  }
  const title = t("impact.answer.title");
  const showRefs = (refs: number[]) => { setEvOpen(true); setLit(refs); };
  return (
    <section ref={measure} aria-label={title} className="flex min-w-0 flex-col gap-4">
      {SECTIONS.map((s) => {
        const items = answer.items.filter((x) => x.section === s.id);
        if (items.length === 0) { return null; }
        return (
          <div key={s.id} className="flex min-w-0 flex-col gap-1">
            <h3 className="border-l-4 border-l-line-strong pl-2 text-base font-semibold text-fg">{t(s.title)}</h3>
            {byArea(items).map((g, gi) => (
              <div key={gi} className={cn("flex min-w-0 border-t border-line-subtle py-1 pl-3", side ? "flex-row gap-4" : "flex-col gap-1")}>
                {g.area ? <h4 className={cn("shrink-0 text-sm font-semibold leading-6 text-fg", side && "w-40")}>{g.area}</h4> : side ? <span aria-hidden="true" className="w-40 shrink-0" /> : null}
                <ul aria-label={g.area || t(s.title)} className="flex min-w-0 flex-1 flex-col text-sm leading-6 text-fg">
                  {g.items.map((x, i) => {
                    return (
                      <li key={i} className="break-words">
                        <InlineText text={x.text} />
                        {x.refs.length > 0 ? (
                          <button type="button" onClick={() => showRefs(x.refs)} aria-label={t("impact.answer.refs_open", { refs: x.refs.join(", ") })}
                            className={cn("ml-1 whitespace-nowrap align-baseline text-xs text-fg-muted underline-offset-2 hover:text-accent-text hover:underline", focusRing)}>
                            {t("impact.answer.refs", { count: x.refs.length })}
                          </button>
                        ) : null}
                      </li>
                    );
                  })}
                </ul>
              </div>
            ))}
          </div>
        );
      })}
      {answer.evidence.length > 0 ? (
        <Fold title={t("impact.answer.evidence")} count={answer.evidence.length} open={evOpen} onOpenChange={(v) => { setEvOpen(v); if (!v) { setLit([]); } }}>
          <ol ref={evList} aria-label={t("impact.answer.evidence")} className="flex min-w-0 flex-col gap-1 text-xs text-fg-secondary">
            {answer.evidence.map((e) => {
              const full = e.label || e.node;
              const short = codeShort(full);
              const on = lit.includes(e.n);
              return (
                <li key={e.n} data-lit={on && e.n === lit[0] ? "" : undefined} className={cn("flex min-w-0 flex-wrap gap-x-2", on && "bg-accent-subtle")}>
                  <span className="tabular-nums">[{e.n}]</span>
                  <span className="break-words text-fg">{short}</span>
                  {short !== full ? <span className="min-w-0 break-all text-fg-muted">{full}</span> : null}
                </li>
              );
            })}
          </ol>
        </Fold>
      ) : null}
      {answer.removed.length > 0 ? <p className="text-xs text-fg-muted">{t("impact.answer.removed", { count: answer.removed.length })}</p> : null}
    </section>
  );
}

/** 질문 화면에 처음 보이는 기능 줄 수 [추정 — 운영 erp 질문 하나가 21개를 냈다, 한 줄씩이라 카드 4개 자리에 8줄]. */
const FEATURES_SHOWN = 8;

/** 영향받는 곳·화면 정거장의 업무 이름(기능 목록에서 고른다 — 이름을 새로 짓지 않음). */
function useNames(ws: string, turn: AskTurn) {
  const t = useT();
  const features = useFeatures(ws || null).data?.features;
  return useMemo(() => {
    const api = (label: string) => t("features.impact.api", { api: label });
    const nameOf = (p: Place) => placeName(features ?? [], p, api);
    const byFile = new Map((turn.places?.list ?? []).map((p) => [`${p.source}:${p.path}`, p]));
    const nameOfCode = (code: string) => {
      const p = byFile.get(code.split("#")[0] ?? code);
      return p ? nameOf(p) : null;
    };
    return { nameOf, nameOfCode };
  }, [features, t, turn.places]);
}

/** 이 차례의 영향 분석: 이 변경이 닿는 기능(결과 맨 위 구역) + AI 가 답하지 못했으면 분석 요점 + 전체 결과 링크. */
function TurnRun({ ws, turn, features }: { ws: string; turn: AskTurn; features: boolean }) {
  const t = useT();
  const run = useImpactRun(ws, turn.runId ?? null).data;
  const graph = run?.state === "done" ? run.graph : undefined;
  const noAnswer = turn.answer && turn.answer.status !== "ok" && turn.answer.status !== "no_code" && turn.answer.status !== "unread";
  // 영향받는 곳 목록이 있으면 요점의 영향 곳·테스트 없는 곳을 되풀이하지 않는다
  const listed = (turn.places?.list.length ?? 0) > 0;
  return (
    <>
      {features && graph && !graph.noCodeChange ? <ByFeature ws={ws} graph={graph} limit={FEATURES_SHOWN} rows /> : null}
      {noAnswer && graph && !graph.noCodeChange && !listed ? <Gist graph={graph} /> : null}
      {turn.runId ? <AppLink to={runHref(turn.runId, turn.threadId)} className={LINK}>{t("impact.thread.full")}</AppLink> : null}
    </>
  );
}

/** 다시 시도 단추의 상태 — 이 차례를 보내는 중(busy)이면 로딩, 다른 일이 진행 중(disabled)이면 누를 수 없다. */
type RetryState = { busy: boolean; disabled: boolean };

function Turn({ ws, turn, showFeatures, last, repeated, asTitle, onRemove, onRetry, retry }: { ws: string; turn: AskTurn; showFeatures: boolean; last: boolean; repeated: boolean; asTitle: boolean; onRemove: (key: string) => void; onRetry?: () => void; retry?: RetryState }) {
  const t = useT();
  const [measureTop, topWidth] = useWidth();
  const topCols = fitCols(topWidth, TOP_COL, 24, 2);
  const leftOut = turn.leftOut?.length ? t("impact.thread.left_out", { names: turn.leftOut.join(", ") }) : null;
  const { nameOf, nameOfCode } = useNames(ws, turn);
  const places = turn.state === "done" && turn.places && turn.places.list.length > 0 ? turn.places : undefined;
  // 흐름 답, 그리고 영향받는 곳 목록이 있는 옛 답·AI 를 못 쓴 답은 바깥 상자 없이 리포트 칸을 쌓는다(칸이 상자 안에 한 겹 더 들어가지 않게)
  const flat = turn.state === "done" && ((!!turn.answer && hasAreas(turn.answer)) || !!places);
  return (
    // 흐름 답 차례는 바깥 상자를 두지 않는다 — 상자는 정거장·카드 두 겹까지
    <li data-flat={flat ? "" : undefined} className={cn("flex min-w-0 flex-col gap-3", flat ? "border-t border-line pt-4" : "border border-line bg-canvas-elevated px-2 py-3 lg:p-4")}>
      <div className="flex min-w-0 flex-col gap-1 empty:hidden">
        {/* ✕ 로 다시 분석한 차례는 같은 질문을 되풀이하지 않고 무엇을 뺐는지를 제목으로 */}
        {/* 화면 제목과 같은 첫 질문은 되풀이하지 않는다 */}
        {asTitle && !(leftOut && repeated) ? null : <p className="whitespace-pre-wrap break-keep text-base font-medium text-fg [overflow-wrap:anywhere]">{leftOut && repeated ? leftOut : turn.question}</p>}
        {leftOut && !repeated ? <p className="break-keep text-sm text-fg-secondary [overflow-wrap:anywhere]">{leftOut}</p> : null}
        {turn.attachLabel || turn.prediction ? (
          <p className="flex min-w-0 flex-wrap gap-x-2 text-xs text-fg-secondary">
            {turn.attachLabel ? <span className="break-all">{t("impact.thread.attached", { label: turn.attachLabel })}</span> : null}
            {turn.prediction ? <span className="break-words">{t("impact.thread.prediction", { text: turn.prediction })}</span> : null}
          </p>
        ) : null}
      </div>
      {/* 분석한 대상 · 본 코드 · 물은 시각을 한 줄에(시각만 따로 한 줄을 차지하지 않게). 좁아서 대상·본 코드 칸이 16rem 도 안 남으면
          시각을 아래 줄로 내린다 — 옆에 두면 「질문에서 / 찾은 대상」·「upstream-chat- / backend」처럼 낱말 중간에서 꺾인다 */}
      <div className="flex min-w-0 flex-wrap items-start gap-x-6">
        <div ref={measureTop} data-cols={topCols} className={topGrid(topCols)}>
          <Targets turn={turn} canRemove={last && turn.found && !working(turn.state)} onRemove={onRemove} />
          {turn.state === "done" && turn.answer?.status !== "no_target" ? <CoverageBar coverage={turn.coverage} /> : null}
        </div>
        <span className="flex min-h-touch shrink-0 items-center whitespace-nowrap text-xs text-fg-muted">{formatTime(turn.createdAt)}</span>
      </div>
      {working(turn.state) ? <Progress turn={turn} /> : null}
      {turn.state === "failed" && onRetry ? <ErrorState title={t("impact.answer.failed")} description={turn.error || undefined} onRetry={onRetry} busy={retry?.busy} disabled={retry?.disabled} /> : null}
      {turn.state === "failed" && !onRetry ? <p role="alert" className="break-words text-sm text-danger">{turn.error ?? t("impact.state.failed")}</p> : null}
      {/* 답이 먼저, 그다음 이 변경이 닿는 기능(앞 몇 개)·요점·전체 결과 */}
      {turn.state === "done" && turn.answer ? <Lead answer={turn.answer} short={hasAreas(turn.answer) && turn.answer.items.some((x) => x.section === "decide")} /> : null}
      {turn.state === "done" && turn.answer ? (hasAreas(turn.answer)
        ? <FlowAnswer answer={turn.answer} flow={turn.flow} owners={turn.owners} places={places} nameOf={nameOf} nameOfCode={nameOfCode} fullHref={turn.runId ? runHref(turn.runId, turn.threadId) : undefined} />
        : <AnswerView answer={turn.answer} onRetry={onRetry} retry={retry} />) : null}
      {/* 영역 이름이 없는 옛 답·AI 를 못 쓴 답도 영향받는 곳은 전부 보인다(흐름 답은 그 안에서 문제 다음에) */}
      {places && !(turn.answer && hasAreas(turn.answer)) ? <PlacesList places={places} items={turn.answer?.items ?? []} nameOf={nameOf} lit={null} who={null} fullHref={turn.runId ? runHref(turn.runId, turn.threadId) : undefined} /> : null}
      {turn.state === "done" && turn.answer?.status !== "no_target" ? <TurnRun ws={ws} turn={turn} features={showFeatures} /> : null}
    </li>
  );
}

/** 이어 묻기: 같은 분석 위에서 다시 답한다("결제 쪽은 빼고", "이 부분 더 자세히"). */
function FollowUp({ busy, pending, error, onAsk }: { busy: boolean; pending: boolean; error: unknown; onAsk: (q: string, done: () => void) => void }) {
  const t = useT();
  const [q, setQ] = useState("");
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (q.trim() && !busy) { onAsk(q.trim(), () => setQ("")); }
  };
  return (
    <form onSubmit={submit} aria-label={t("impact.followup.form")} className="flex min-w-0 flex-col gap-2">
      <TextField multiline label={t("impact.followup.label")} value={q} onValueChange={({ value }) => setQ(value)} placeholder={t("impact.followup.placeholder")} textareaProps={{ rows: 2 }} />
      {error ? <InlineMessage tone="danger">{describeError(error)}</InlineMessage> : null}
      <div>
        <Button type="submit" variant="primary" disabled={!q.trim() || busy}>{pending ? t("impact.ask.asking") : t("impact.ask.submit")}</Button>
      </div>
    </form>
  );
}

/**
 * 변경 영향 스레드 `/impact/threads/:id`: 차례마다 질문 · 분석한 대상(업무 이름 먼저, 찾은 대상은 ✕) · 진행 · 이 변경이 닿는 기능 ·
 * 답(근거 번호) · 전체 결과 링크. 맨 아래 이어 묻기. 같은 분석을 다시 쓰는 이어 묻기는 기능 구역을 되풀이하지 않는다.
 */
export function ThreadPage() {
  const { id = "" } = useParams();
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? "";
  const q = useAskThread(ws || null, id);
  const ask = useAsk(ws);
  const retry = useRetryTurn(ws);
  const th = q.data;
  useScreenTitle(th?.title ?? null);
  usePageActions(null);
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (q.error && !th) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  if (!th) { return <ErrorState description={t("impact.thread.not_found")} />; }
  const turns = th.turns ?? [];
  // 가운데 차례를 다시 시도하면 그 차례가 진행 중이 된다 — 끝 차례만 보지 않는다
  const busy = ask.isPending || retry.isPending || turns.some((x) => working(x.state));
  // 다른 창이 먼저 다시 돌렸으면(409) 안내하고 대화를 다시 읽어 그 진행을 보인다
  const retryRefused = (err: unknown) => {
    const refused = err instanceof ApiError && err.status === 409;
    notify(describeError(err), refused ? "info" : "error");
    if (refused) { void q.refetch(); }
  };
  const remove = (turn: AskTurn, key: string) => {
    ask.mutate({ threadId: th.id, question: turn.question, ...(turn.prediction ? { prediction: turn.prediction } : {}), targets: turn.targets.filter((x) => x.key !== key) },
      { onError: (err) => notify(describeError(err), "error") });
  };
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <ol aria-label={t("impact.thread.turns")} className="flex min-w-0 flex-col gap-4">
        {turns.map((turn, i) => (
          <Turn key={turn.id} ws={ws} turn={turn} last={i === turns.length - 1 && !ask.isPending} repeated={i > 0 && turn.question === turns[i - 1]?.question}
            asTitle={i === 0 && turn.question.trim() === (th.title ?? "").trim()}
            showFeatures={Boolean(turn.runId) && turn.runId !== turns[i - 1]?.runId} onRemove={(key) => remove(turn, key)}
            onRetry={retryable(turn) ? () => { if (!busy) { retry.mutate(turn.id, { onError: (err) => retryRefused(err) }); } } : undefined}
            retry={{ busy: retry.isPending && retry.variables === turn.id, disabled: busy && !(retry.isPending && retry.variables === turn.id) }} />
        ))}
      </ol>
      <FollowUp busy={busy} pending={ask.isPending} error={ask.error}
        onAsk={(question, done) => ask.mutate({ threadId: th.id, question }, { onSuccess: done })} />
    </div>
  );
}
