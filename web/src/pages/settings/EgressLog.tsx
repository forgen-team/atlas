import { useState } from "react";
import { Download } from "lucide-react";
import { Button, EmptyState, ErrorState, ListSkeleton, Section, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { formatDateTime } from "@/src/shared/lib/format";
import { downloadUrl, useEgressLog, useLlmSettings, type EgressRow } from "./api";
import { PointName } from "./points";

/** 이 브라우저의 지역 날짜(YYYY-MM-DD). */
function localDay(d: Date): string {
  const pad = (n: number) => String(n).padStart(2, "0");
  return `${d.getFullYear()}-${pad(d.getMonth() + 1)}-${pad(d.getDate())}`;
}

function daysAgo(n: number): string {
  const d = new Date();
  d.setDate(d.getDate() - n);
  return localDay(d);
}

/** 지점의 서버 라벨(모르는 지점의 이름으로만 쓴다 — 아는 지점은 사전 이름). */
function usePointLabels(ws: string): (point: string) => string | undefined {
  const points = useLlmSettings(ws).data?.points ?? [];
  return (point) => points.find((p) => p.point === point)?.label;
}

function LogTable({ rows, labelOf }: { rows: EgressRow[]; labelOf: (point: string) => string | undefined }) {
  const t = useT();
  return (
    <div className="overflow-x-auto border border-line">
      <table aria-label={t("settings.ai.log")} className="w-full min-w-[40rem] text-sm">
        <thead className="whitespace-nowrap bg-canvas-subtle text-left text-xs text-fg-secondary">
          <tr>
            <th className="px-3 py-2">{t("settings.ai.col_time")}</th><th className="px-3 py-2">{t("settings.ai.col_point")}</th><th className="px-3 py-2">{t("settings.ai.col_provider_model")}</th>
            <th className="px-3 py-2 text-right">{t("settings.ai.col_evidence")}</th><th className="px-3 py-2 text-right">{t("settings.ai.col_bytes")}</th><th className="px-3 py-2 text-right">{t("settings.ai.col_masked")}</th>
            <th className="px-3 py-2">{t("settings.ai.col_result")}</th><th className="px-3 py-2">{t("settings.ai.col_sha")}</th>
          </tr>
        </thead>
        <tbody className="divide-y divide-line-subtle tabular-nums">
          {rows.map((r) => (
            <tr key={r.id}>
              <td className="whitespace-nowrap px-3 py-2">{formatDateTime(r.at)}</td>
              <td className="px-3 py-2"><PointName point={r.point} label={labelOf(r.point)} /></td>
              <td className="px-3 py-2 text-fg-secondary">{r.provider} · {r.model}</td>
              <td className="whitespace-nowrap px-3 py-2 text-right">{r.evidenceIds.length}</td>
              <td className="whitespace-nowrap px-3 py-2 text-right">{r.bytes.toLocaleString("ko-KR")}</td>
              <td className="whitespace-nowrap px-3 py-2 text-right">{r.redactions.total}</td>
              <td className="whitespace-nowrap px-3 py-2">{r.ok ? <span className="text-success">{t("settings.ai.ok")}</span> : <span className="text-danger" title={r.error}>{t("settings.ai.failed")}</span>}</td>
              <td className="px-3 py-2 font-mono text-xs text-fg-muted" title={r.payloadSha256}>{r.payloadSha256.slice(0, 12)}</td>
            </tr>
          ))}
        </tbody>
      </table>
    </div>
  );
}

/** 전송 기록(설계 §8.3): 날짜별 조회와 CSV 내보내기 — 본문 원문은 저장하지 않아 해시·크기·마스킹 수만 보인다. */
export function EgressLog({ ws }: { ws: string }) {
  const t = useT();
  const [from, setFrom] = useState(() => daysAgo(6));
  const [to, setTo] = useState(() => localDay(new Date()));
  const log = useEgressLog(ws, from, to);
  const labelOf = usePointLabels(ws);
  const csv = downloadUrl(ws, `/egress?${new URLSearchParams({ from, to, format: "csv" }).toString()}`);
  return (
    <Section title={t("settings.ai.log")}>
      <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end gap-3">
        <TextField label={t("settings.ai.from")} value={from} onValueChange={({ value }) => setFrom(value)} className="w-40" inputProps={{ type: "date", max: to }} />
        <TextField label={t("settings.ai.to")} value={to} onValueChange={({ value }) => setTo(value)} className="w-40" inputProps={{ type: "date", min: from }} />
        <Button asChild variant="secondary"><a href={csv} download><Download className="h-4 w-4" aria-hidden="true" />{t("settings.export_csv")}</a></Button>
      </div>
      {log.isLoading ? <ListSkeleton rows={2} />
        : log.error ? <ErrorState onRetry={() => void log.refetch()} description={describeError(log.error)} />
        : (log.data ?? []).length === 0 ? <EmptyState title={t("settings.ai.log_empty")} />
        : <LogTable rows={log.data ?? []} labelOf={labelOf} />}
      </div>
    </Section>
  );
}
