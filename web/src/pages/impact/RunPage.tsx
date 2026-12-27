import { useMemo } from "react";
import { ErrorState, ListSkeleton } from "@forgen-team/ui";
import { useNavigate, useParams } from "react-router-dom";
import { fetchImpactMarkdown, useImpactRun, useRerun, type ImpactRun } from "@/src/pages/code/impact/api";
import { ResultView } from "@/src/pages/code/impact/ResultView";
import { useFeatures } from "@/src/pages/features/api";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { useReadOnly } from "@/src/shared/lib/read-only";
import { usePageActions, useScreenTitle, type PageAction } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { ByFeature } from "./ByFeature";
import { runName } from "./featureGroups";
import { runHref } from "./ImpactPage";

async function copyResult(ws: string, id: string, done: string, failed: (error: string) => string) {
  try {
    await navigator.clipboard.writeText(await fetchImpactMarkdown(ws, id));
    notify(done);
  } catch (err) {
    console.warn("atlas: copy impact result failed", err);
    notify(failed(describeError(err)), "error");
  }
}

/**
 * 페이지 동작: `다시 분석` · `결과 복사`. Witems 사본의 브랜치·PR 결과는 다시 분석하지 않는다 — 사본은 git 이 없어
 * 직접 다시 돌릴 수 없고, 다시 물으려면 변경 영향에서 같은 브랜치·PR 을 붙여 묻는다(맥이 분석한다).
 */
function useRunActions(ws: string, run: ImpactRun | undefined): PageAction[] {
  const t = useT();
  const navigate = useNavigate();
  const readOnly = useReadOnly();
  const rerun = useRerun(ws);
  return useMemo(() => {
    if (!run || run.state === "queued" || run.state === "running") { return []; }
    const noGit = __WITEMS__ && readOnly && run.input.kind !== "symbols";
    const copy: PageAction = { id: "copy", label: t("impact.run.copy"), kind: "more", icon: "copy",
      onSelect: () => void copyResult(ws, run.id, t("impact.run.copied"), (error) => t("impact.run.copy_failed", { error })) };
    if (noGit) { return [copy]; }
    const again = () => rerun.mutate(run.id, { onSuccess: (next) => navigate(runHref(next.id)), onError: (err) => notify(describeError(err), "error") });
    return [{ id: "rerun", label: t("impact.run.rerun"), icon: "refresh-cw", onSelect: again }, copy];
  }, [run, readOnly, rerun, navigate, t, ws]);
}

/**
 * 변경 영향 결과 `/impact/runs/:id`: 머리 제목은 업무 이름(기능·브랜치·PR), 첫 구역은 이 변경이 닿는 기능(기능별 영향·규칙·테스트),
 * 그 아래 전체 결과(그래프·목록 — 코드 이름은 여기서만). 분석 중이면 진행, 실패면 이유(ResultView).
 */
export function RunPage() {
  const { id = "" } = useParams();
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? "";
  const q = useImpactRun(ws || null, id);
  const features = useFeatures(ws || null).data?.features;
  const run = q.data;
  useScreenTitle(run ? runName(run.input, run.label, features ?? [], t) : null);
  usePageActions(useRunActions(ws, run));
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (q.error && !run) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  if (!run) { return <ErrorState description={t("impact.page.not_found")} />; }
  return (
    <div className="flex min-w-0 flex-col gap-6">
      {/* 코드가 안 바뀐 변경(문서·설정만)은 기능별 영향도 전체 결과도 없다 — '코드 변경 없음' 한 구역만(ResultView) */}
      {run.state === "done" && run.graph && !run.graph.noCodeChange ? <ByFeature ws={ws} graph={run.graph} /> : null}
      <section aria-label={t("impact.run.full")} className="flex min-w-0 flex-col gap-2">
        {run.state === "done" && !run.graph?.noCodeChange ? <h2 className="text-base font-medium text-fg">{t("impact.run.full")}</h2> : null}
        <ResultView ws={ws} runId={run.id} />
      </section>
    </div>
  );
}
