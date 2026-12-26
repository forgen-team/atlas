import { useState } from "react";
import { ExternalLink } from "lucide-react";
import { cn } from "@/src/shared/lib/cn";
import { notify } from "@/src/shared/lib/notice";
import { Button, InlineMessage, ListSkeleton, Section, Select } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { formatDateTime } from "@/src/shared/lib/format";
import { READ_ONLY_REASON } from "@/src/shared/lib/read-only";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { destinationText, providerLabel, providerNote, providerReason } from "./provider-text";
import { effectiveProvider, useConsent, useLlmSettings, useLlmStatus, usePreview, useTestCall, type EgressPreview, type LlmSettings } from "./api";
import { pointLabel } from "./points";

const KINDS = new Set(["code_span", "commit", "pr", "pr_comment", "issue", "issue_comment", "doc_section", "slack_thread", "metric", "human"]);

/** 근거 종류의 화면 이름 — 모르는 종류는 코드 그대로. */
function kindLabel(t: ReturnType<typeof useT>, kind: string): string {
  return KINDS.has(kind) ? t(`settings.ai.kind.${kind}` as MessageKey) : kind;
}

/** "외부로 나가는 것" 표(설계 §8.3): 공급자·목적지·보관 정책 안내 — 판단은 사용자가 공급자 약관과 회사 정책을 대조해 한다. */
function OutboundTable({ current }: { current: string }) {
  const t = useT();
  const status = useLlmStatus();
  if (status.isLoading) { return <ListSkeleton rows={2} />; }
  const providers = (status.data?.providers ?? []).filter((p) => p.name !== "none");
  const rows = providers.map((p) => ({
    p,
    label: providerLabel(t, p),
    inUse: p.name === current,
    reason: !p.available && p.reason ? providerReason(t, p, status.data!) : undefined,
    destination: destinationText(t, p.name, p.destination) || "—",
    note: providerNote(t, p),
  }));
  const terms = (url?: string) => url
    ? <a href={url} target="_blank" rel="noreferrer" className="ml-1 inline-flex items-center gap-1 text-accent-text underline-offset-2 hover:underline">{t("settings.ai.terms")}<ExternalLink className="h-3 w-3" aria-hidden="true" /></a>
    : null;
  // Words break only between words (the page default, overflow-wrap:anywhere, cut "subscripti/on");
  // keep-all stops Korean from breaking inside a word ("주세/요"); a code value breaks only after _ or = (wrapCode).
  const words = "[overflow-wrap:normal] [word-break:keep-all]";
  return (
    <>
      {/* phone: one block per provider, no sideways scroll */}
      <ul aria-label={t("settings.ai.outbound")} className="flex flex-col divide-y divide-line-subtle border border-line sm:hidden">
        {rows.map((r) => (
          <li key={r.p.name} aria-current={r.inUse ? "true" : undefined} className={cn("flex flex-col gap-1 px-3 py-2 text-sm", words, r.inUse && "bg-accent-subtle")}>
            <p className="text-fg">{r.label}{r.inUse ? <span className="ml-1 text-xs text-accent-text">{t("settings.ai.in_use")}</span> : null}</p>
            {r.reason ? <p className="text-xs text-fg-muted">{wrapCode(r.reason)}</p> : null}
            <p className="text-fg-secondary"><span className="text-xs text-fg-muted">{t("settings.ai.col_destination")} </span>{r.destination}</p>
            <p className="text-fg-secondary"><span className="text-xs text-fg-muted">{t("settings.ai.col_retention")} </span>{r.note}{terms(r.p.termsUrl)}</p>
          </li>
        ))}
      </ul>
      <div className="hidden border border-line sm:block">
        <table aria-label={t("settings.ai.outbound")} className={cn("w-full table-fixed text-sm", words)}>
          <colgroup><col className="w-[30%]" /><col className="w-[30%]" /><col className="w-[40%]" /></colgroup>
          <thead className="whitespace-nowrap bg-canvas-subtle text-left text-xs text-fg-secondary">
            <tr><th className="px-3 py-2">{t("settings.ai.col_provider")}</th><th className="px-3 py-2">{t("settings.ai.col_destination")}</th><th className="px-3 py-2">{t("settings.ai.col_retention")}</th></tr>
          </thead>
          <tbody className="divide-y divide-line-subtle">
            {rows.map((r) => (
              <tr key={r.p.name} aria-current={r.inUse ? "true" : undefined} className={cn(r.inUse && "bg-accent-subtle")}>
                <th scope="row" className="px-3 py-2 text-left align-top font-normal text-fg">
                  {r.label}{r.inUse ? <span className="ml-1 text-xs text-accent-text">{t("settings.ai.in_use")}</span> : null}
                  {r.reason ? <p className="text-xs text-fg-muted">{wrapCode(r.reason)}</p> : null}
                </th>
                <td className="px-3 py-2 align-top text-fg-secondary">{r.destination}</td>
                <td className="px-3 py-2 align-top text-fg-secondary">{r.note}{terms(r.p.termsUrl)}</td>
              </tr>
            ))}
          </tbody>
        </table>
      </div>
    </>
  );
}

/** A code value (ATLAS_LLM_PROVIDER=none) may break only after "_" or "=" — never inside a word. */
function wrapCode(text: string) {
  return text.split(/(?<=[_=])/).flatMap((part, i) => (i === 0 ? [part] : [<wbr key={i} />, part]));
}

/** 동의는 L6 한 지점의 예시로 받지만 보내는 것은 켜진 지점 전부다 — 비용이 가장 큰(Opus) 지점은 이름으로 모두 알린다. */
function CostlyPoints({ points }: { points: Array<{ point: string; model: string }> }) {
  const t = useT();
  if (points.length === 0) return null;
  return (
    <div role="note" aria-label={t("settings.ai.preview_costly_label")} className="flex flex-col gap-1 border-l-2 border-warning pl-3">
      <p className="text-sm text-fg">
        {t("settings.ai.preview_costly")}{" "}
        {points.map((c, i) => <span key={c.point}>{i > 0 ? " · " : ""}<strong>{pointLabel(t, c.point)}</strong></span>)}
      </p>
      <p className="text-xs text-fg-secondary">{t("settings.ai.preview_costly_off")} <code className="font-mono">{wrapCode("ATLAS_LLM_PROVIDER_<POINT>=none")}</code> ({t("settings.ai.preview_costly_eg")} <code className="font-mono">{wrapCode(`ATLAS_LLM_PROVIDER_${points[0]!.point}=none`)}</code>)</p>
    </div>
  );
}

function PreviewView({ preview }: { preview: EgressPreview }) {
  const t = useT();
  const shares = preview.sources.map((s) => `${kindLabel(t, s.kind)} ${Math.round(s.ratio * 100)}%`).join(" · ");
  return (
    <div aria-label={t("settings.ai.preview")} role="region" className="flex flex-col gap-3 border border-line p-4">
      <p className="text-sm text-fg">
        {t("settings.ai.preview_lead")} <strong className="tabular-nums">{t("settings.ai.preview_evidence", { count: preview.evidence })}</strong>{t("settings.ai.preview_about")}{" "}
        <span className="tabular-nums">{(preview.estInputTokens + preview.estOutputTokens).toLocaleString()}</span> {t("settings.ai.preview_tokens")}{" "}
        {t("settings.ai.preview_cost")} <span className="tabular-nums">${preview.estCostUsd.toFixed(4)}</span> <span className="text-xs text-fg-muted">{t("settings.ai.preview_estimate")}</span>
      </p>
      <p className="text-xs text-fg-secondary">{preview.model} · {destinationText(t, preview.provider, preview.destination) || t("settings.ai.not_sent")}{shares ? ` · ${t("settings.ai.by_source", { shares })}` : ""}</p>
      <CostlyPoints points={preview.costlyPoints ?? []} />
      {preview.refused.length > 0 ? <p className="text-xs text-warning">{t("settings.ai.refused", { count: preview.refused.length })}</p> : null}
      {preview.samples.length === 0 ? <p className="text-sm text-fg-muted">{t("settings.ai.no_samples")}</p> : (
        <>
        <h4 className="text-xs font-semibold text-fg-secondary">{t("settings.ai.samples")} <span className="font-normal tabular-nums text-fg-muted">{t("settings.ai.samples_of", { shown: preview.samples.length, count: preview.evidence })}</span></h4>
        <ol aria-label={t("settings.ai.samples")} className="flex flex-col gap-2">
          {preview.samples.map((s) => (
            <li key={s.evidenceId} className="flex flex-col gap-1">
              <p className="text-xs text-fg-secondary">{kindLabel(t, s.kind)} · {s.label}{s.masked > 0 ? ` · ${t("settings.ai.masked_now", { count: s.masked })}` : ""}</p>
              <pre className="max-h-40 overflow-auto whitespace-pre-wrap break-all bg-canvas-subtle p-2 font-mono text-xs text-fg">{s.text}</pre>
            </li>
          ))}
        </ol>
        </>
      )}
    </div>
  );
}

function ConsentStatus({ s }: { s: LlmSettings }) {
  const t = useT();
  if (s.envProvider === "none") {
    return <p className="text-sm text-fg-secondary">{t("settings.ai.env_off_pre")} <strong>{t("settings.ai.env_off_word")}</strong> {t("settings.ai.env_off_post")}</p>;
  }
  if (effectiveProvider(s) === "none") {
    return <p className="text-sm text-fg-secondary">{t("settings.ai.off_pre")} <strong>{t("settings.ai.off_word")}</strong>{t("settings.ai.off_post")}</p>;
  }
  if (s.consentValid && s.consent) {
    return <p className="text-sm text-success">{t("settings.ai.consented", { at: formatDateTime(s.consent.at), by: s.consent.by, destination: destinationText(t, s.consent.provider, s.consent.destination) })}</p>;
  }
  return <p className="text-sm text-warning">{t("settings.ai.not_consented")}{s.consent ? ` · ${t("settings.ai.consent_stale")}` : ""}</p>;
}

function PreviewControls({ ws, s, preview }: { ws: string; s: LlmSettings; preview: ReturnType<typeof usePreview> }) {
  const t = useT();
  const [point, setPoint] = useState("L6");
  return (
    <div className="flex flex-wrap items-end gap-2">
      <Select label={t("settings.ai.preview_point")} value={point} onValueChange={setPoint}
        options={s.points.map((p) => ({ value: p.point, label: pointLabel(t, p.point, p.label), description: p.point }))} />
      <Button onClick={() => preview.mutate(point)} disabled={preview.isPending || !ws}>{t("settings.ai.preview_button")}</Button>
    </div>
  );
}

function ConsentControls({ ws, s, readOnly }: { ws: string; s: LlmSettings; readOnly: boolean }) {
  const t = useT();
  const preview = usePreview(ws);
  const consent = useConsent(ws);
  const test = useTestCall(ws);
  const actionError = preview.error ?? consent.error ?? test.error;
  const give = () => consent.mutate("give", { onSuccess: () => { preview.reset(); notify(t("settings.ai.consent_recorded")); } });
  const canWrite = !readOnly;
  return (
    <div className="flex flex-col gap-3">
      <div className="flex flex-wrap items-end gap-2">
        <PreviewControls ws={ws} s={s} preview={preview} />
        {canWrite && s.consentValid ? <Button variant="ghost" onClick={() => consent.mutate("revoke", { onSuccess: () => notify(t("settings.ai.consent_revoked")) })}>{t("settings.ai.revoke")}</Button> : null}
        {canWrite && s.consentValid ? <Button onClick={() => test.mutate(undefined, { onSuccess: (r) => notify(t("settings.ai.test_ok", { model: r.model, text: r.text })) })} disabled={test.isPending}>{test.isPending ? t("settings.ai.sending") : t("settings.ai.test")}</Button> : null}
      </div>
      {readOnly ? <ReadOnlyNote>{READ_ONLY_REASON.settings}</ReadOnlyNote> : null}
      {actionError ? <InlineMessage tone="danger">{describeError(actionError)}</InlineMessage> : null}
      {preview.data ? <PreviewView preview={preview.data} /> : null}
      {canWrite && preview.data && !s.consentValid && effectiveProvider(s) !== "none" ? (
        <div><Button variant="primary" onClick={give} disabled={consent.isPending}>{t("settings.ai.agree")}</Button></div>
      ) : null}
    </div>
  );
}

/** 외부 전송 범위·동의(설계 §8.3): 목적지 표 → 동의 상태 → 미리보기(근거 수·토큰·비용·소스 비율·마스킹 표본 3건) → 동의. */
export function EgressSection({ ws, readOnly }: { ws: string; readOnly: boolean }) {
  const t = useT();
  const settings = useLlmSettings(ws);
  const s = settings.data;
  return (
    <Section title={t("settings.ai.outbound")}>
      <div className="flex flex-col gap-3">
        <OutboundTable current={s ? effectiveProvider(s) : "none"} />
        {s ? <ConsentStatus s={s} /> : null}
        {s && effectiveProvider(s) !== "none" ? <ConsentControls ws={ws} s={s} readOnly={readOnly} /> : null}
      </div>
    </Section>
  );
}
