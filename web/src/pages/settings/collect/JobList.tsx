import type { Job, JobState, Source } from "@/src/shared/api/types";
import { t, useT, type MessageKey } from "@/src/shared/i18n";
import { cn } from "@/src/shared/lib/cn";
import { formatTime } from "@/src/shared/lib/format";

const STATE_LABEL: Record<JobState, MessageKey> = {
  queued: "settings.collect.job.queued", running: "settings.collect.job.running", done: "settings.collect.job.done", failed: "settings.collect.job.failed",
};
const STATE_CLASS: Record<JobState, string> = {
  queued: "bg-canvas-subtle text-fg-secondary",
  running: "bg-accent-subtle text-accent-text",
  done: "bg-success-subtle text-success",
  failed: "bg-danger-subtle text-danger",
};
const KIND_LABEL: Record<string, MessageKey> = { snapshot: "settings.collect.job.snapshot", pull: "settings.collect.job.pull" };

function field(value: unknown, key: string): unknown {
  return value !== null && typeof value === "object" ? (value as Record<string, unknown>)[key] : undefined;
}

/** 작업 한 줄 요약: 대상 소스 이름 + (스냅샷이면) 커밋·파일 수. */
export function jobSummary(job: Job, sources: readonly Source[]): string {
  const sourceId = field(job.input, "sourceId") ?? field(job.input, "source_id");
  const name = sources.find((s) => s.id === sourceId)?.name ?? (field(job.result, "sourceName") as string | undefined) ?? "";
  const commit = field(job.result, "commit");
  const files = field(job.result, "files");
  const parts = [name];
  if (field(job.result, "skipped") === true) { parts.push(t("settings.collect.job.unchanged")); }
  else if (typeof commit === "string" && commit) { parts.push(commit.slice(0, 7)); }
  if (typeof files === "number") { parts.push(t("settings.collect.job.files", { count: files.toLocaleString("en-US") })); }
  return parts.filter(Boolean).join(" · ");
}

/** Claude 경유 소스를 읽는 중인 작업인가(도구 한 번에 약 25초라 오래 걸린다). */
function isSlowClaudeJob(job: Job, sources: readonly Source[]): boolean {
  if (job.state !== "queued" && job.state !== "running") { return false; }
  const sourceId = field(job.input, "sourceId") ?? field(job.input, "source_id");
  return (sources.find((s) => s.id === sourceId)?.kind ?? "").endsWith("-claude");
}

export function JobList({ jobs, sources }: { jobs: Job[]; sources: readonly Source[] }) {
  const tr = useT();
  const label = (key: MessageKey | undefined, fallback: string) => (key ? tr(key) : fallback);
  return (
    <ul aria-label={tr("settings.collect.jobs")} className="divide-y divide-line border border-line bg-canvas-elevated">
      {jobs.slice(0, 20).map((job) => (
        <li key={job.id} className="flex flex-col gap-1 px-4 py-2">
          <div className="flex items-center gap-2 text-sm">
            <span className={cn("shrink-0 whitespace-nowrap px-2 text-xs font-medium leading-5", STATE_CLASS[job.state] ?? STATE_CLASS.queued)}>{label(STATE_LABEL[job.state], job.state)}</span>
            <span className="shrink-0 whitespace-nowrap font-medium text-fg">{label(KIND_LABEL[job.kind], job.kind)}</span>
            <span className="min-w-0 truncate text-fg-secondary">{jobSummary(job, sources)}</span>
          </div>
          <p className="text-xs text-fg-muted">
            {formatTime(job.createdAt)}
            {job.finishedAt ? ` → ${formatTime(job.finishedAt)}` : ""}
            {job.attempts > 1 ? ` · ${tr("settings.collect.job.attempts", { count: job.attempts })}` : ""}
          </p>
          {isSlowClaudeJob(job, sources) ? <p className="text-xs text-fg-muted">{tr("settings.collect.job.slow")}</p> : null}
          {job.lastError ? <p className="text-xs text-danger">{job.lastError}</p> : null}
        </li>
      ))}
    </ul>
  );
}
