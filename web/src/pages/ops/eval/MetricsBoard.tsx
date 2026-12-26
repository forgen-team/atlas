import { Copy } from "lucide-react";
import { Button, ErrorState, ListSkeleton } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { describeError } from "@/src/shared/api/client";
import { cn } from "@/src/shared/lib/cn";
import { notify } from "@/src/shared/lib/notice";
import { fetchReport, useRunMetrics, type Metric } from "./api";
import { STATUS_LABELS, STATUS_TONE } from "./labels";

function MetricRow({ m }: { m: Metric }) {
  const t = useT();
  return (
    <li className="flex flex-col gap-1 px-3 py-3 fold:flex-row fold:items-start fold:justify-between fold:gap-4">
      <div className="flex min-w-0 flex-col gap-0.5">
        <span className="text-sm font-medium text-fg">
          {m.label}
          {m.auto ? <span className="ml-1.5 text-xs font-normal text-fg-secondary">{t("ops.metrics.auto_tag")}</span> : null}
        </span>
        <span className="text-xs text-fg-muted">{m.definition}</span>
        {m.note ? <span className="text-xs text-fg-secondary">{m.note}</span> : null}
      </div>
      <div className="flex shrink-0 flex-col items-start gap-1 fold:items-end">
        <span className="text-sm text-fg tabular-nums">{m.display}</span>
        <span className="text-xs text-fg-secondary">{t("ops.metrics.target", { target: m.target })}{m.estimated ? ` ${t("ops.metrics.estimated_tag")}` : ""}</span>
        <span className={cn(" px-2 py-0.5 text-xs", STATUS_TONE[m.status])}>{STATUS_LABELS[m.status]}</span>
      </div>
    </li>
  );
}

/** 지표 9개 + 합격선 대조(색) + 보고서 복사(설계 §1.3 표). */
export function MetricsBoard({ ws, runId, ready }: { ws: string; runId: string; ready: boolean }) {
  const t = useT();
  const q = useRunMetrics(ws, runId, ready);
  if (!ready) { return <p className="text-sm text-fg-secondary">{t("ops.metrics.wait")}</p>; }
  if (q.isLoading) { return <ListSkeleton rows={4} />; }
  if (q.error || !q.data) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  const m = q.data.metrics;
  const copy = async () => {
    try {
      await navigator.clipboard.writeText(await fetchReport(ws, runId));
      notify(t("ops.metrics.copied"));
    } catch (err) {
      notify(describeError(err), "error");
    }
  };
  return (
    <section aria-labelledby="eval-metrics-heading" className="flex flex-col gap-3">
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="eval-metrics-heading" className="text-base">{t("ops.metrics.heading")}</h2>
        <Button onClick={() => void copy()}><Copy className="h-4 w-4" aria-hidden="true" />{t("ops.metrics.copy")}</Button>
      </div>
      <p className="text-sm text-fg-secondary">
        {t("ops.metrics.summary", { items: m.items, judged: m.judged })} · <strong className={m.pending ? "text-warning" : "text-fg"}>{t("ops.metrics.pending", { count: m.pending })}</strong>
        {m.errors ? ` · ${t("ops.metrics.errors", { count: m.errors })}` : ""} · {t("ops.metrics.overall")} <span className={cn(" px-2 py-0.5 text-xs", STATUS_TONE[m.verdict])}>{STATUS_LABELS[m.verdict]}</span>
      </p>
      <p className="text-xs text-fg-muted">{t("ops.metrics.note")}</p>
      <ul aria-label={t("ops.metrics.list")} className="flex flex-col divide-y divide-line-subtle rounded-xl border border-line">
        {m.metrics.map((x) => <MetricRow key={x.key} m={x} />)}
      </ul>
    </section>
  );
}
