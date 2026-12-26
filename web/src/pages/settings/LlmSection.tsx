import { useState, type FormEvent } from "react";
import { Button, Checkbox, ErrorState, InlineMessage, ListSkeleton, RadioGroup, Section, TextField, useMediaQuery } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { cn } from "@/src/shared/lib/cn";
import { notify } from "@/src/shared/lib/notice";
import { cliProblem } from "./provider-text";
import { useLlmSettings, useLlmStatus, useSaveLlmSettings, type DenyList, type LlmSettings, type LlmSettingsInput, type OutputLanguage, type PointRow, type ProviderName } from "./api";
import { JOURNEY_POINT, JourneyAutoField } from "./JourneyAutoField";
import { OutputLanguageField } from "./OutputLanguageField";
import { pointLabel } from "./points";

// 제품 이름(Anthropic API·claude-gateway)은 번역하지 않는다. claude-gateway 는 Witems 전용이라 공개 빌드(__WITEMS__ 꺼짐)에는 이름이 남지 않는다(QA-05).
const PROVIDERS: Array<{ id: ProviderName; label: MessageKey | string }> = [
  { id: "none", label: "settings.ai.provider_none" },
  { id: "claudecli", label: "settings.ai.provider_claudecli" },
  { id: "anthropic", label: "Anthropic API" },
  ...(__WITEMS__ ? [{ id: "gateway" as const, label: "claude-gateway" }] : []),
];

interface FormState extends LlmSettingsInput {
  anthropicApiKey: string;
  journeyAutoLimit: number;
  journeyRetryLimit: number;
  outputLanguage: OutputLanguage;
}

function toForm(s: LlmSettings): FormState {
  return {
    provider: s.provider, gatewayUrl: s.gatewayUrl, maxCallsPerDay: s.maxCallsPerDay, maxUsdPerDay: s.maxUsdPerDay,
    points: s.points.map(({ point, model, enabled }) => ({ point, model, enabled })),
    deny: { paths: s.deny.paths ?? [], channels: s.deny.channels ?? [], projectKeys: s.deny.projectKeys ?? [], maxBytes: s.deny.maxBytes },
    journeyAutoLimit: s.journeyAutoLimit,
    journeyRetryLimit: s.journeyRetryLimit,
    outputLanguage: s.outputLanguageSetting,
    anthropicApiKey: "",
  };
}

/** claude CLI 상태 줄 — claude CLI 를 고른 때만(다른 공급자를 골랐는데 CLI 경고가 남던 문제, oss-r6 S5). */
function CliStatusLine({ provider }: { provider: ProviderName }) {
  const t = useT();
  const status = useLlmStatus();
  const cli = status.data?.claudeCli;
  // Under ATLAS_LLM_PROVIDER=none the warning below the picker (EnvProviderNote) says it once.
  if (provider !== "claudecli" || !cli || !status.data || status.data.envProvider === "none") { return null; }
  const text = cli.installed && cli.loggedIn
    ? t("settings.ai.cli_signed_in", { method: cli.authMethod ?? "", plan: cli.subscription ?? "", version: cli.version ?? "" })
    : cliProblem(t, status.data);
  return <p className={cn("text-xs", cli.installed && cli.loggedIn ? "text-success" : "text-warning")}>{text}</p>;
}

function ProviderPicker({ value, onChange }: { value: ProviderName; onChange: (v: ProviderName) => void }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      <RadioGroup label={t("settings.ai.provider")} name="provider" value={value} onValueChange={(v) => onChange(v as ProviderName)}
        options={PROVIDERS.map((p) => ({ value: p.id, label: p.label.startsWith("settings.") ? t(p.label as MessageKey) : p.label }))} />
      <CliStatusLine provider={value} />
    </div>
  );
}

/** 환경 변수 ATLAS_LLM_PROVIDER 가 있으면 저장한 공급자보다 먼저 적용됨을 한 줄로. */
function EnvProviderNote({ env }: { env?: ProviderName }) {
  const t = useT();
  if (!env) { return null; }
  return env === "none"
    ? <InlineMessage tone="warning">{t("settings.ai.env_off")}</InlineMessage>
    : <InlineMessage tone="neutral">{t("settings.ai.env_provider", { env })}</InlineMessage>;
}

/**
 * 지점은 사람 말 이름만(코드 L1~L10 은 전송 기록에만, oss-r6 S8). 모델 칸은 `claude-sonnet-5-5` 가 잘리지 않는 폭을 칸 자체가 가진다 — 표 칸의 min-width 는 브라우저가 무시한다.
 * 공급자가 꺼져 있으면(off) 켬 칸은 비우고 막는다 — 저장한 스위치 값은 그대로 두고 보내기만 한다.
 */
function PointsTable({ rows, labels, off, onChange }: { rows: FormState["points"]; labels: PointRow[]; off: boolean; onChange: (rows: FormState["points"]) => void }) {
  const t = useT();
  const set = (i: number, patch: Partial<FormState["points"][number]>) => onChange(rows.map((r, j) => (j === i ? { ...r, ...patch } : r)));
  const name = (point: string, label?: string) => pointLabel(t, point, label);
  // 폰(640 미만): 표 대신 지점마다 한 칸 — 모델 입력칸(15rem)이 표를 화면 밖으로 밀던 문제(r4 B3 qa, 375 en)
  const phone = useMediaQuery("(max-width: 639px)");
  if (phone) {
    return (
    <ul aria-label={t("settings.ai.points")} className="flex flex-col divide-y divide-line-subtle border border-line">
      {rows.map((r, i) => {
        const meta = labels.find((l) => l.point === r.point);
        return (
          <li key={r.point} className="flex flex-col gap-2 px-3 py-2 text-sm">
            <div className="flex items-center justify-between gap-3">
              <span className="min-w-0 text-fg">{name(r.point, meta?.label)}</span>
              <Checkbox checked={!off && r.enabled} disabled={off} onCheckedChange={(enabled) => set(i, { enabled })} inputProps={{ "aria-label": t("settings.ai.point_on", { name: name(r.point, meta?.label) }) }} />
            </div>
            <TextField value={r.model} placeholder={meta?.defaultModel} onValueChange={({ value }) => set(i, { model: value })} inputProps={{ "aria-label": t("settings.ai.point_model", { name: name(r.point, meta?.label) }) }} />
          </li>
        );
      })}
    </ul>
    );
  }
  return (
    <div className="overflow-x-auto border border-line">
      <table aria-label={t("settings.ai.points")} className="w-full text-sm">
        <thead className="bg-canvas-subtle text-left text-xs text-fg-secondary">
          <tr><th className="px-3 py-2">{t("settings.ai.col_point")}</th><th className="w-px whitespace-nowrap px-3 py-2">{t("settings.ai.col_on")}</th><th className="px-3 py-2">{t("settings.ai.col_model")}</th></tr>
        </thead>
        <tbody className="divide-y divide-line-subtle">
          {rows.map((r, i) => {
            const meta = labels.find((l) => l.point === r.point);
            const name = pointLabel(t, r.point, meta?.label);
            return (
              <tr key={r.point}>
                <th scope="row" className="px-3 py-2 text-left font-normal text-fg">{name}</th>
                <td className="px-3 py-2"><Checkbox checked={!off && r.enabled} disabled={off} onCheckedChange={(enabled) => set(i, { enabled })} inputProps={{ "aria-label": t("settings.ai.point_on", { name }) }} /></td>
                <td className="w-1/2 px-3 py-2"><TextField className="min-w-[15rem]" value={r.model} placeholder={meta?.defaultModel} onValueChange={({ value }) => set(i, { model: value })} inputProps={{ "aria-label": t("settings.ai.point_model", { name }) }} /></td>
              </tr>
            );
          })}
        </tbody>
      </table>
    </div>
  );
}

function ListArea({ label, hint, value, onChange }: { label: string; hint: string; value: string[]; onChange: (v: string[]) => void }) {
  return <TextField multiline label={label} description={hint} value={value.join("\n")} onValueChange={({ value: v }) => onChange(v.split("\n"))} textareaProps={{ rows: 3 }} />;
}

/** 보내지 않음 목록(설계 §8.2) — 근거 문장이 이 경로·채널·프로젝트 키를 가리키면 요청 전체를 보내지 않는다. */
function DenyEditor({ value, onChange }: { value: DenyList; onChange: (v: DenyList) => void }) {
  const t = useT();
  return (
    <section aria-labelledby="deny-heading" className="flex flex-col gap-3">
      <h3 id="deny-heading" className="text-sm font-medium">{t("settings.ai.deny")}</h3>
      <div className="grid gap-3 md:grid-cols-3">
        <ListArea label={t("settings.ai.deny_paths")} hint={t("settings.ai.deny_paths_hint")} value={value.paths} onChange={(paths) => onChange({ ...value, paths })} />
        <ListArea label={t("settings.ai.deny_channels")} hint={t("settings.ai.deny_channels_hint")} value={value.channels} onChange={(channels) => onChange({ ...value, channels })} />
        <ListArea label={t("settings.ai.deny_keys")} hint={t("settings.ai.deny_keys_hint")} value={value.projectKeys} onChange={(projectKeys) => onChange({ ...value, projectKeys })} />
      </div>
    </section>
  );
}

function KeyFields({ form, settings, set }: { form: FormState; settings: LlmSettings; set: (p: Partial<FormState>) => void }) {
  const t = useT();
  if (form.provider === "anthropic") {
    const k = settings.anthropicKey;
    const hint = k.set ? t("settings.ai.key_saved", { hint: `${k.hint ?? ""}${k.source === "env" ? ` ${t("settings.ai.key_env")}` : ""}` }) : t("settings.ai.key_new");
    return <TextField label={t("settings.ai.key")} value={form.anthropicApiKey} onValueChange={({ value }) => set({ anthropicApiKey: value })} description={hint}
      inputProps={{ type: "password", autoComplete: "off" }} />;
  }
  if (__WITEMS__ && form.provider === "gateway") {
    return <TextField label={t("settings.ai.gateway")} placeholder="http://claude-gateway:8080" value={form.gatewayUrl} onValueChange={({ value }) => set({ gatewayUrl: value })}
      inputProps={{ type: "url" }} />;
  }
  return null;
}

/** 가장 비싼 모델 계열(Opus)이 붙은 지점 — 묻기·영향 설명. 공급자를 처음 켤 때 꺼 둔 채로 시작한다(감사 r7 N17). */
const STARTS_ON = new Set(["L7"]);

function isCostly(model: string | undefined): boolean {
  return /opus/i.test(model ?? "");
}

function LlmForm({ settings, ws }: { settings: LlmSettings; ws: string }) {
  const t = useT();
  const [form, setForm] = useState<FormState>(() => toForm(settings));
  const save = useSaveLlmSettings(ws);
  const set = (patch: Partial<FormState>) => setForm((f) => ({ ...f, ...patch }));
  // 꺼짐 → 공급자를 고르는 순간: 비용이 낮은 지점만 켜고, 비싼 모델(Opus)이 붙은 지점은 사용자가 직접 켜게 한다.
  // 단 영향 설명(L7)은 켠 채로 — 변경 영향 화면의 주 입력(자연어 묻기)이 그것으로 답한다(2026-12-09 오너, 서버 egress.StartsOn 과 같다).
  // 저장한 공급자가 이미 켜져 있던 경우(다른 공급자로 바꿈)나 이미 고른 스위치는 건드리지 않는다.
  const pickProvider = (provider: ProviderName) => setForm((f) => {
    if (f.provider !== "none" || provider === "none") { return { ...f, provider }; }
    const points = f.points.map((r) => (!STARTS_ON.has(r.point) && isCostly(r.model || settings.points.find((l) => l.point === r.point)?.defaultModel) ? { ...r, enabled: false } : r));
    return { ...f, provider, points };
  });
  const costlyOff = form.provider !== "none" && form.points.some((r) => !r.enabled && isCostly(r.model || settings.points.find((l) => l.point === r.point)?.defaultModel));
  function submit(event: FormEvent) {
    event.preventDefault();
    const { anthropicApiKey, ...rest } = form;
    save.mutate({ ...rest, ...(anthropicApiKey.trim() ? { anthropicApiKey } : {}) }, {
      onSuccess: () => { set({ anthropicApiKey: "" }); notify(t("settings.ai.saved")); },
    });
  }
  return (
    <form onSubmit={submit} className="flex flex-col gap-4" aria-label={t("settings.ai.form")}>
      <ProviderPicker value={form.provider} onChange={pickProvider} />
      <EnvProviderNote env={settings.envProvider} />
      <KeyFields form={form} settings={settings} set={set} />
      <div id="ai-points" className="scroll-mt-4">
        <PointsTable rows={form.points} labels={settings.points} off={form.provider === "none" || settings.envProvider === "none"} onChange={(points) => set({ points })} />
      </div>
      {costlyOff ? <p className="text-xs text-fg-muted">{t("settings.ai.costly_off")}</p> : null}
      <div id="ai-limits" className="grid scroll-mt-4 gap-3 sm:grid-cols-2">
        <TextField label={t("settings.ai.max_calls")} value={String(form.maxCallsPerDay)} onValueChange={({ value }) => set({ maxCallsPerDay: Number(value) || 0 })}
          description={t("settings.ai.max_calls_hint", { count: settings.today.calls })} inputProps={{ type: "number", min: 0, inputMode: "numeric" }} />
        <TextField label={t("settings.ai.max_usd")} value={String(form.maxUsdPerDay)} onValueChange={({ value }) => set({ maxUsdPerDay: Number(value) || 0 })}
          description={t("settings.ai.max_usd_hint", { cost: settings.today.costUsd.toFixed(4) })} inputProps={{ type: "number", min: 0, step: "0.01", inputMode: "decimal" }} />
      </div>
      <JourneyAutoField value={form} onChange={set}
        disabled={form.provider === "none" || !form.points.find((p) => p.point === JOURNEY_POINT)?.enabled} />
      <OutputLanguageField value={form.outputLanguage} env={settings.envOutputLanguage} onChange={(outputLanguage) => set({ outputLanguage })} />
      <DenyEditor value={form.deny} onChange={(deny) => set({ deny })} />
      {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
      <div><Button type="submit" variant="primary" disabled={save.isPending}>{save.isPending ? t("settings.ai.saving") : t("settings.ai.save")}</Button></div>
    </form>
  );
}

/** AI 공급자(단독판만)·지점별 모델·하루 상한·보내지 않음 목록(설계 §3 S9, §6.2, §8.2). */
export function LlmSection({ ws }: { ws: string }) {
  const t = useT();
  const settings = useLlmSettings(ws);
  return (
    <Section title={t("settings.ai.section")}>
      {settings.isLoading ? <ListSkeleton rows={3} />
        : settings.error || !settings.data ? <ErrorState onRetry={() => void settings.refetch()} description={describeError(settings.error)} />
        : <LlmForm key={`${ws}-${settings.dataUpdatedAt}`} settings={settings.data} ws={ws} />}
    </Section>
  );
}
