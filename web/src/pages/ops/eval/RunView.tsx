import { useT } from "@/src/shared/i18n";
import { formatTime } from "@/src/shared/lib/format";
import { ErrorState, ListSkeleton } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useRunDetail } from "./api";
import { JudgePanel } from "./JudgePanel";
import { MetricsBoard } from "./MetricsBoard";
import { runLabel } from "./RunsSection";

/** 실행 하나: 설정 스냅샷·진행 → 판정(문항 하나씩) → 지표·합격선 대조. */
export function RunView({ ws, runId }: { ws: string; runId: string }) {
  const t = useT();
  const q = useRunDetail(ws, runId);
  if (q.isLoading) { return <ListSkeleton rows={4} />; }
  if (q.error || !q.data) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  const { run, results } = q.data;
  const running = run.state === "queued" || run.state === "running";
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <div className="flex flex-col gap-1">
        <p className="text-sm text-fg">{runLabel(run)}</p>
        <p className="break-all text-xs text-fg-secondary">
          {formatTime(run.startedAt)} · {t("ops.run.snapshot", { group: snapshotCount(run.config.snapshotGroup) || t("ops.run.snapshot_none") })} · {t("ops.run.judged", { judged: run.judged, total: run.total })}
        </p>
        {running ? <p role="status" className="text-sm text-fg-secondary">{t("ops.run.running", { done: run.done, total: run.total })}</p> : null}
        {run.state === "failed" ? <p role="alert" className="text-sm text-danger">{t("ops.run.failed", { error: run.error ?? "" })}</p> : null}
      </div>
      {running ? null : <JudgePanel ws={ws} runId={runId} results={results} />}
      <MetricsBoard ws={ws} runId={runId} ready={!running} />
    </div>
  );
}

// The run's snapshot group is a comma-joined list of internal snapshot IDs — show how many, not the IDs (#139 qa).
function snapshotCount(group: string | undefined): string {
  const n = (group ?? "").split(",").filter((id) => id.trim() !== "").length;
  return n > 0 ? String(n) : "";
}
