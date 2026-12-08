import { useEffect, useState, type ReactNode } from "react";
import { useLocation, useParams } from "react-router-dom";
import { ErrorState, ListSkeleton } from "@wooo-jin/ui";
import { AnswerFlow } from "@/src/pages/ask/AnswerFlow";
import { useJourney, useNarrate } from "@/src/pages/code/flow/journey/api";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useReadOnly } from "@/src/shared/lib/read-only";
import { usePageActions, useScreenTitle, useScreenWidth } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { AI_POINT } from "@/src/pages/settings/api";
import { AiButton } from "@/src/shared/ui/AiOff";
import { windowDays } from "@/src/shared/lib/people";
import { useFeature, useNarrateRules, type FeatureDetail } from "./api";
import { fileName, journeyName } from "./nodeNames";
import { flowLine } from "./FeaturesPage";
import { ImpactSection } from "./ImpactSection";
import { ShownRunProvider } from "./shownRun";

const sectionClass = "flex min-w-0 flex-col gap-3 border border-line bg-canvas-elevated p-4 md:p-5";

function Section({ id, title, children }: { id: string; title: string; children: ReactNode }) {
  return (
    <section aria-labelledby={id} className={sectionClass}>
      <h2 id={id} className="scroll-mt-16 text-lg font-semibold text-fg">{title}</h2>
      {children}
    </section>
  );
}

/** ① 어떻게 동작해: 업무 말 한 줄 → (주 API 를 부르는 화면이 있으면) 화면을 따라간 설명 → 코드 호출 흐름도. */
function HowItWorks({ ws, f }: { ws: string; f: FeatureDetail }) {
  const t = useT();
  const readOnly = useReadOnly();
  const journey = f.journeys?.find((j) => j.routes.includes(f.main));
  const detail = useJourney(ws, journey?.id ?? null);
  const narrate = useNarrate(ws, journey?.id ?? "", () => undefined);
  const story = detail.data?.narration;
  const [all, setAll] = useState(false);
  const chart = all && f.chartFull ? f.chartFull : f.chart;
  // 업무 말 줄은 화면 이름·표 이름처럼 코드에서 읽은 사람 말이 있을 때만 — "<파일 이름> → 저장 <기능>" 처럼 동사만 붙여 만든 한 줄은 제목과 같은 말이라 뺀다(감사 r7 S15)
  const steps = flowLine(f, t);
  return (
    <Section id="feature-how" title={t("features.page.how")}>
      {steps.length > 1 ? (
        <div className="flex flex-col gap-1">
          <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.how.steps")}</h3>
          <ol className="flex flex-wrap items-center gap-x-2 gap-y-1 text-sm text-fg">
            {steps.map((p, i) => (
              <li key={i} className="flex items-center gap-2">
                {i > 0 ? <span aria-hidden="true" className="text-fg-muted">→</span> : null}
                <span className="border border-line bg-canvas px-2 py-1">{p}</span>
              </li>
            ))}
          </ol>
        </div>
      ) : null}
      {journey ? (
        <div className="flex flex-col gap-1">
          <h3 className="text-xs font-semibold text-fg-secondary">
            {t("features.page.how.story")} · {journeyName(journey) || <span className="font-normal text-fg-muted">{fileName(journey.file)}</span>}
          </h3>
          {story && story.steps.length > 0 ? (
            <ol className="flex list-decimal flex-col gap-1 pl-5 text-sm text-fg">
              {story.steps.map((s, i) => <li key={i}>{s.text}</li>)}
            </ol>
          ) : readOnly ? null : (
            <div className="flex flex-wrap items-center gap-2">
              <AiButton ws={ws} point={AI_POINT.story} size="sm" variant="secondary" disabled={narrate.busy} onClick={narrate.run}>
                {narrate.busy ? t("features.page.how.story_making") : t("features.page.how.story_make")}
              </AiButton>
              {narrate.error ? <span role="alert" className="text-xs text-danger">{describeError(narrate.error)}</span> : null}
            </div>
          )}
        </div>
      ) : null}
      <AnswerFlow flow={chart} wide={false} title={t("features.page.how.chart")} onMore={f.chartFull && !all ? () => setAll(true) : undefined} />
    </Section>
  );
}

/** ③ 주의할 규칙: 이 기능 코드에 걸린 규칙을 문장으로. 아직 코드로만 적힌 규칙은 접고 [문장으로 바꾸기]. */
function WatchOut({ ws, f, onSent }: { ws: string; f: FeatureDetail; onSent: () => void }) {
  const t = useT();
  const readOnly = useReadOnly();
  const run = useNarrateRules(ws, f.id);
  const readable = f.rules.filter((r) => r.readable);
  const code = f.rules.filter((r) => !r.readable);
  return (
    <Section id="feature-watch" title={t("features.page.watch")}>
      {f.rules.length === 0 ? <p className="text-sm text-fg-muted">{t("features.page.watch.none")}</p> : null}
      {readable.length > 0 ? (
        <ul className="flex flex-col gap-1">
          {readable.map((r) => {
            const where = r.where ?? [];
            const places = Math.max(where.length, r.cards?.length ?? 1);
            return (
              <li key={r.id}>
                <details className="group">
                  <summary className={cn("flex min-h-touch cursor-pointer items-baseline gap-2 py-1 text-sm text-fg", focusRing)}>
                    <span aria-hidden="true" className="text-warning">!</span>
                    <span className="min-w-0 flex-1">
                      {r.text}
                      {places > 1 ? <span className="ml-1 text-xs text-fg-secondary">({t("features.page.watch.places", { count: places })})</span> : null}
                    </span>
                    {r.tested ? <span className="shrink-0 border border-line px-1 text-xs text-fg-secondary">{t("features.page.watch.tested")}</span> : null}
                    <span aria-hidden="true" className="shrink-0 text-xs text-fg-muted group-open:rotate-90">▸</span>
                  </summary>
                  {where.length > 0 ? (
                    <p className="flex flex-wrap items-baseline gap-x-2 pb-1 pl-5 text-xs text-fg-secondary">
                      <span>{t("features.page.watch.where")}</span>
                      {where.map((w) => (
                        <span key={`${w.file}#${w.code}`} className="flex min-w-0 items-baseline gap-1">
                          {w.name ? <span className="text-fg">{w.name}</span> : null}
                          <span className="font-mono text-fg-muted">{w.name ? w.code : `${w.file.split("/").pop() ?? w.file} › ${w.code}`}</span>
                        </span>
                      ))}
                    </p>
                  ) : null}
                </details>
              </li>
            );
          })}
        </ul>
      ) : null}
      {code.length > 0 ? (
        <details className="border-t border-line-subtle pt-2">
          <summary className={cn("cursor-pointer text-sm text-fg-secondary", focusRing)}>{t("features.page.watch.code", { count: code.length })}</summary>
          <ul className="mt-2 flex flex-col gap-1">
            {code.map((r) => <li key={r.id} className="truncate font-mono text-xs text-fg-muted">{r.text}</li>)}
          </ul>
        </details>
      ) : null}
      {code.length > 0 && !readOnly ? (
        <div className="flex flex-wrap items-center gap-2">
          <AiButton ws={ws} point={AI_POINT.rules} size="sm" variant="secondary" disabled={run.isPending || run.isSuccess} onClick={() => run.mutate(undefined, { onSuccess: onSent })}>
            {t("features.page.watch.make")}
          </AiButton>
          {run.isPending ? <span className="text-xs text-fg-muted">{t("features.page.watch.making")}</span> : null}
          {run.isSuccess ? <span role="status" className="text-xs text-fg-secondary">{t("features.page.watch.sent", { count: run.data?.cards ?? 0 })}</span> : null}
          {run.error ? <span role="alert" className="text-xs text-danger">{describeError(run.error)}</span> : null}
        </div>
      ) : null}
    </Section>
  );
}

/** ④ 코드 위치: 펼치면 API · 파일 · 표. */
function CodePlaces({ f }: { f: FeatureDetail }) {
  const t = useT();
  return (
    <details id="feature-code" className={cn(sectionClass, "scroll-mt-16")}>
      <summary className={cn("cursor-pointer text-lg font-semibold text-fg", focusRing)}>{t("features.page.code")}</summary>
      <div className="grid grid-cols-1 gap-4 lg:grid-cols-3">
        <div className="flex min-w-0 flex-col gap-1">
          <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.code.routes", { count: f.routes.length })}</h3>
          <ul className="flex flex-col gap-0.5">
            {f.routes.map((r) => <li key={r.key} className="min-w-0 truncate font-mono text-xs text-fg" title={r.target}>{r.label}</li>)}
          </ul>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.code.files", { count: f.files.length })}</h3>
          <ul className="flex flex-col gap-0.5">
            {f.files.map((k) => <li key={k} className="min-w-0 truncate font-mono text-xs text-fg" title={k}>{k.slice(k.indexOf(":") + 1)}</li>)}
          </ul>
        </div>
        <div className="flex min-w-0 flex-col gap-1">
          <h3 className="text-xs font-semibold text-fg-secondary">{t("features.page.code.tables", { count: f.tables?.length ?? 0 })}</h3>
          <ul className="flex flex-wrap gap-1">
            {(f.tables ?? []).map((x) => <li key={`${x.source}:${x.name}`} className={cn("border px-1.5 text-xs", x.write ? "border-warning text-fg" : "border-line text-fg-secondary")}>{x.name}</li>)}
          </ul>
        </div>
      </div>
    </details>
  );
}

/** 기능 페이지 `/features/:id`: ① 어떻게 동작 ② 이걸 바꾸면 영향 ③ 주의할 규칙 ④ 코드 위치. */
/** 주소의 `#code`·`#watch`(영향 결과·근거에서 온 링크) → 그 자리로 내려가고, 접힌 코드 위치면 편다. */
function usePlaceFromHash(ready: boolean) {
  const { hash } = useLocation();
  useEffect(() => {
    if (!ready || !hash) { return; }
    const el = document.getElementById(`feature-${hash.slice(1)}`);
    if (el instanceof HTMLDetailsElement) { el.open = true; }
    el?.scrollIntoView?.({ block: "start", behavior: "smooth" });
  }, [ready, hash]);
}

export function FeaturePage() {
  const t = useT();
  const { id = "" } = useParams();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? "";
  const [poll, setPoll] = useState(false);
  const q = useFeature(ws || null, id, poll);
  useScreenWidth("full");
  useScreenTitle(q.data?.name);
  usePageActions(null);
  usePlaceFromHash(Boolean(q.data));
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  // 다시 읽다 실패해도 읽어 둔 기능은 그대로 둔다 — 페이지 전체를 오류 화면으로 바꾸면 문서가 줄며 스크롤이 0 으로 깎인다.
  if (!q.data) { return <ErrorState onRetry={() => void q.refetch()} description={q.error ? describeError(q.error) : t("features.page.not_found")} />; }
  const f = q.data;
  return (
    <ShownRunProvider key={f.id}>
    <div className="flex flex-col gap-4">
      <header className="flex flex-col gap-1">
        {f.line ? <p className="text-base text-fg">{f.line}</p> : null}
        <p className="flex flex-wrap gap-x-3 text-xs text-fg-muted">
          <span>{t("features.stat.changes", { days: windowDays(f.window) ?? 0, count: f.changes })}</span>
          <span>{t("features.stat.rules", { count: f.rules.length })}</span>
        </p>
      </header>
      <HowItWorks ws={ws} f={f} />
      <ImpactSection ws={ws} f={f} className={sectionClass} />
      <WatchOut ws={ws} f={f} onSent={() => setPoll(true)} />
      <CodePlaces f={f} />
    </div>
    </ShownRunProvider>
  );
}
