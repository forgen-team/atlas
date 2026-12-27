import { useState } from "react";
import { FilePlus2, Play } from "lucide-react";
import { Button, Checkbox, ErrorState, InlineMessage, ListSkeleton } from "@forgen-team/ui";
import { t, useT } from "@/src/shared/i18n";
import { describeError } from "@/src/shared/api/client";
import { cn } from "@/src/shared/lib/cn";
import { formatTime } from "@/src/shared/lib/format";
import { labelsOf } from "@/src/shared/lib/labels-of";
import { notify } from "@/src/shared/lib/notice";
import {
  useAuditRuns, useAuditSettings, useEvalDraft, useSaveAuditSettings, useStartAudit,
  type AuditMetric, type AuditRun,
} from "./audit-api";

const STATE_LABEL: Record<AuditRun["state"], string> = labelsOf({ queued: "ops.run.state.queued", running: "ops.audit.state.running", done: "ops.run.state.done", failed: "ops.run.state.failed" });
const TRIGGER_LABEL: Record<AuditRun["trigger"], string> = labelsOf({ manual: "ops.audit.trigger.manual", daily: "ops.audit.trigger.daily" });
/** 추세 막대에 쓰는 회차 수(오래된 것 → 새것). */
const TREND_RUNS = 10;

interface Point { runId: string; at: string; value: number }

/** 같은 지표·같은 판정판끼리만 이어 본다(판정 기준이 바뀌면 이전 회차와 섞지 않음). */
const seriesKey = (m: AuditMetric) => `${m.key}@${m.version ?? 0}`;

/** 지표 key·판정판 → 완료 회차의 값(새것 먼저). 자료 없음·오류 회차는 건너뛴다. */
function history(runs: AuditRun[]): Map<string, Point[]> {
  const out = new Map<string, Point[]>();
  for (const r of runs) {
    if (r.state !== "done") { continue; }
    for (const m of r.report?.metrics ?? []) {
      if (m.status !== "ok" || m.value === null) { continue; }
      const list = out.get(seriesKey(m)) ?? [];
      list.push({ runId: r.id, at: r.startedAt, value: m.value });
      out.set(seriesKey(m), list);
    }
  }
  return out;
}

const pp = (v: number) => t("ops.audit.pp", { value: `${v > 0 ? "+" : v < 0 ? "−" : ""}${Math.abs(Math.round(v * 1000) / 10)}` });

function Delta({ m, points }: { m: AuditMetric; points: Point[] }) {
  const t = useT();
  if (m.status !== "ok" || m.value === null || points.length < 2) {
    return <span className="text-xs text-fg-muted">{t("ops.audit.no_previous")}</span>;
  }
  const d = points[0].value - points[1].value;
  if (Math.abs(d) < 0.0005) { return <span className="text-xs text-fg-secondary">{t("ops.audit.no_change")}</span>; }
  const better = d > 0 === m.higherIsBetter;
  return (
    <span className={cn("text-xs tabular-nums", better ? "text-success" : "text-danger")}>
      {better ? t("ops.audit.better", { delta: pp(d) }) : t("ops.audit.worse", { delta: pp(d) })}
    </span>
  );
}

/** 작은 막대 추세(새 차트 라이브러리 없이) — 가장 큰 값에 맞춰 높이를 정한다. */
function Trend({ label, points }: { label: string; points: Point[] }) {
  const t = useT();
  const series = points.slice(0, TREND_RUNS).reverse();
  if (series.length < 2) { return null; }
  const top = Math.max(...series.map((p) => p.value), 0.0001);
  const text = series.map((p) => `${formatTime(p.at)} ${Math.round(p.value * 1000) / 10}%`).join(", ");
  return (
    <div role="img" aria-label={t("ops.audit.trend", { label, values: text })} className="flex h-6 items-end gap-0.5">
      {series.map((p) => (
        <span key={p.runId} title={`${formatTime(p.at)} · ${Math.round(p.value * 1000) / 10}%`}
          className="w-1.5 rounded-sm bg-fg-secondary" style={{ height: `${Math.max(8, (p.value / top) * 100)}%` }} />
      ))}
    </div>
  );
}

function MetricRow({ m, points }: { m: AuditMetric; points: Point[] }) {
  const t = useT();
  const noData = m.status !== "ok";
  return (
    <li className="flex flex-col gap-1 px-3 py-3 fold:flex-row fold:items-start fold:justify-between fold:gap-4">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="text-sm font-medium text-fg">
          {m.label}<span className="ml-1.5 text-xs font-normal text-fg-secondary">{t("ops.metrics.estimated_tag")}</span>
        </span>
        <span className="text-xs text-fg-muted">{m.definition}</span>
        <span className="text-xs text-fg-secondary">{t("ops.audit.condition", { condition: m.condition })}</span>
        {m.reason ? <span className="text-xs text-warning">{m.status === "error" ? t("ops.audit.error", { reason: m.reason }) : t("ops.audit.skipped", { reason: m.reason })}</span> : null}
      </div>
      <div className="flex shrink-0 flex-col items-start gap-1 fold:items-end">
        <span className={cn("text-sm tabular-nums", noData ? "text-fg-secondary" : "text-fg")}>{m.display}</span>
        <Delta m={m} points={points} />
        <Trend label={m.label} points={points} />
      </div>
    </li>
  );
}

function DailySwitch({ ws }: { ws: string }) {
  const t = useT();
  const settings = useAuditSettings(ws);
  const save = useSaveAuditSettings(ws);
  return (
    <Checkbox label={t("ops.audit.daily")} disabled={settings.isLoading || save.isPending}
      checked={settings.data?.daily ?? true} onCheckedChange={(daily) => save.mutate(daily)} />
  );
}

/** "문항 초안 만들기" — 이슈·문서·Slack·PR 에서 평가 문항 초안을 만든다(서버가 아직 없으면 안내만). */
function DraftButton({ ws }: { ws: string }) {
  const t = useT();
  const draft = useEvalDraft(ws);
  const [unsupported, setUnsupported] = useState(false);
  const go = () => draft.mutate(undefined, {
    onSuccess: (res) => {
      if ("unsupported" in res) {
        setUnsupported(true);
        return;
      }
      notify(t("ops.audit.drafting", { job: res.jobId }));
    },
  });
  return (
    <div className="flex flex-col gap-1">
      <div>
        <Button disabled={draft.isPending} onClick={go}><FilePlus2 className="h-4 w-4" aria-hidden="true" />{t("ops.audit.draft")}</Button>
      </div>
      {unsupported ? <p role="status" className="text-xs text-fg-secondary">{t("ops.audit.draft_unsupported")}</p> : null}
      {draft.error ? <InlineMessage tone="danger">{describeError(draft.error)}</InlineMessage> : null}
    </div>
  );
}

function LastRunLine({ run }: { run: AuditRun }) {
  const t = useT();
  return (
    <p className="text-sm text-fg-secondary">
      {t("ops.audit.last", { time: formatTime(run.startedAt) })} · {TRIGGER_LABEL[run.trigger] ?? run.trigger} · {STATE_LABEL[run.state] ?? run.state}
      {run.error ? <span className="text-danger"> — {run.error}</span> : null}
    </p>
  );
}

/** 설정 > 평가의 "자동 점검": 지금 점검, 지표별 최근 값·이전 대비·추세, 측정 조건, 매일 실행 스위치. */
export function AuditSection({ ws }: { ws: string }) {
  const t = useT();
  const runs = useAuditRuns(ws);
  const start = useStartAudit(ws);
  const list = runs.data ?? [];
  const latest = list[0];
  const shown = list.find((r) => r.state === "done" && r.report);
  const points = history(list);
  const busy = start.isPending || latest?.state === "queued" || latest?.state === "running";
  return (
    <section aria-labelledby="audit-heading" className="flex flex-col gap-3">
      <h2 id="audit-heading" className="text-base">{t("ops.audit.heading")}</h2>
      <p className="text-sm text-fg-secondary">
        {t("ops.audit.intro")}
      </p>
      <div className="flex flex-col gap-3 rounded-xl border border-line p-4">
        <div className="flex flex-wrap items-center gap-3">
          <Button variant="primary" disabled={busy} onClick={() => start.mutate()}>
            <Play className="h-4 w-4" aria-hidden="true" />{busy ? t("ops.audit.busy") : t("ops.audit.start")}
          </Button>
          <DailySwitch ws={ws} />
        </div>
        {start.error ? <InlineMessage tone="danger">{describeError(start.error)}</InlineMessage> : null}
        <DraftButton ws={ws} />
      </div>
      {runs.isLoading ? <ListSkeleton rows={3} />
        : runs.error ? <ErrorState onRetry={() => void runs.refetch()} description={describeError(runs.error)} />
        : !latest ? <p className="text-sm text-fg-secondary">{t("ops.audit.empty")}</p>
        : (
          <>
            <LastRunLine run={latest} />
            {shown?.report ? (
              <ul aria-label={t("ops.audit.list")} className="flex flex-col divide-y divide-line-subtle rounded-xl border border-line">
                {shown.report.metrics.map((m) => <MetricRow key={m.key} m={m} points={points.get(seriesKey(m)) ?? []} />)}
              </ul>
            ) : null}
          </>
        )}
    </section>
  );
}
