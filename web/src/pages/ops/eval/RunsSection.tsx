import { useState } from "react";
import { useNavigate } from "react-router-dom";
import { Play } from "lucide-react";
import { t, useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { formatTime } from "@/src/shared/lib/format";
import { labelsOf } from "@/src/shared/lib/labels-of";
import { Button, Checkbox, ErrorState, InlineMessage, ListSkeleton } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { effectiveProvider, useLlmSettings } from "@/src/pages/settings/api";
import { useEvalRuns, useStartRun, type EvalRun } from "./api";

const STATE_LABEL: Record<string, string> = labelsOf({ queued: "ops.run.state.queued", running: "ops.run.state.running", done: "ops.run.state.done", failed: "ops.run.state.failed" });

export function runLabel(r: EvalRun): string {
  const parts = [r.config.pilot ? t("ops.run.pilot") : t("ops.run.full"), t("ops.run.items", { count: r.total })];
  if (r.config.repeat === 2) { parts.push(t("ops.run.repeat2")); }
  parts.push(r.config.llm ? `${r.config.provider} · ${r.config.model}` : t("ops.run.pack_only"));
  return parts.join(" · ");
}

function Check({ checked, onChange, children }: { checked: boolean; onChange: (v: boolean) => void; children: string }) {
  return <Checkbox label={children} checked={checked} onCheckedChange={onChange} />;
}

/** 실행 시작(시범 10 / 전체, 2회 반복, AI 없이) — 공급자가 none 이면 근거 묶음만 평가된다는 안내. */
function StartForm({ ws, itemCount }: { ws: string; itemCount: number }) {
  const t = useT();
  const navigate = useNavigate();
  const settings = useLlmSettings(ws);
  const start = useStartRun(ws);
  const [pilot, setPilot] = useState(true);
  const [repeat, setRepeat] = useState(true);
  const [noLlm, setNoLlm] = useState(false);
  const providerNone = !!settings.data && effectiveProvider(settings.data) === "none";
  const packOnly = noLlm || providerNone;
  const go = () => start.mutate({ pilot, repeat: repeat ? 2 : 1, noLlm }, {
    onSuccess: (run) => navigate(`/ops/eval?run=${encodeURIComponent(run.id)}`),
  });
  return (
    <div role="group" aria-label={t("ops.eval.run_title")} className="flex flex-col gap-3 rounded-xl border border-line p-4">
      <div className="flex flex-wrap gap-4">
        <Check checked={pilot} onChange={setPilot}>{t("ops.run.opt_pilot")}</Check>
        <Check checked={repeat} onChange={setRepeat}>{t("ops.run.opt_repeat")}</Check>
        <Check checked={noLlm} onChange={setNoLlm}>{t("ops.run.opt_no_llm")}</Check>
      </div>
      {packOnly ? (
        <p role="note" className="rounded-md bg-warning-subtle px-3 py-2 text-sm text-warning">
          {providerNone ? `${t("ops.run.provider_none")} ` : ""}{t("ops.run.pack_only_note")}
        </p>
      ) : (
        <p className="text-xs text-fg-muted">{t("ops.run.llm_note")}</p>
      )}
      {start.error ? <InlineMessage tone="danger">{describeError(start.error)}</InlineMessage> : null}
      <div>
        <Button variant="primary" disabled={itemCount === 0 || start.isPending} onClick={go}>
          <Play className="h-4 w-4" aria-hidden="true" />{pilot ? t("ops.run.start_pilot", { count: Math.min(10, itemCount) }) : t("ops.run.start_full", { count: itemCount })}
        </Button>
      </div>
    </div>
  );
}

/** 실행 시작과 회차 목록(누르면 판정·지표). */
export function RunsSection({ ws, itemCount }: { ws: string; itemCount: number }) {
  const t = useT();
  const runs = useEvalRuns(ws);
  return (
    <section aria-labelledby="eval-runs-heading" className="flex flex-col gap-3">
      <h2 id="eval-runs-heading" className="text-base">{t("ops.run.heading")}</h2>
      <StartForm ws={ws} itemCount={itemCount} />
      {runs.isLoading ? <ListSkeleton rows={2} />
        : runs.error ? <ErrorState onRetry={() => void runs.refetch()} description={describeError(runs.error)} />
        : (runs.data ?? []).length === 0 ? null : (
          <ul aria-label={t("ops.run.list")} className="flex flex-col divide-y divide-line-subtle rounded-xl border border-line">
            {(runs.data ?? []).map((r) => (
              <li key={r.id}>
                <AppLink to={`/ops/eval?run=${encodeURIComponent(r.id)}`} className="flex flex-col gap-0.5 px-3 py-2 hover:bg-canvas-hover fold:flex-row fold:items-center fold:justify-between">
                  <span className="min-w-0 text-sm text-fg">{runLabel(r)}</span>
                  <span className="shrink-0 text-xs text-fg-secondary tabular-nums">
                    {STATE_LABEL[r.state] ?? r.state} · {t("ops.run.progress", { done: r.done, judged: r.judged, total: r.total })} · {formatTime(r.startedAt)}
                  </span>
                </AppLink>
              </li>
            ))}
          </ul>
        )}
    </section>
  );
}
