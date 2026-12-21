import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import { apiBase } from "@/src/shared/config/runtime";

/** 설정 화면이 쓰는 API(S14) — /v1/workspaces/{ws}/settings/llm · /egress/* · /export/settings, 앱 수준 /v1/llm/status. */
export type ProviderName = "claudecli" | "anthropic" | "gateway" | "none";
/** AI 가 쓰는 출력 언어 */
export type OutputLanguage = "en" | "ko";

export interface PointRow {
  point: string;
  label: string;
  model: string;
  defaultModel: string;
  enabled: boolean;
  /** 지금 보내는가 — 서버(egress Settings.Enabled)가 공급자·환경 변수·스위치를 보고 정한다 */
  sends?: boolean;
}

export interface SecretState {
  set: boolean;
  hint?: string;
  source?: "stored" | "env";
}

export interface Consent {
  at: string;
  by: string;
  provider: string;
  destination: string;
}

export interface DenyList {
  paths: string[];
  channels: string[];
  projectKeys: string[];
  maxBytes?: number;
}

export interface LlmSettings {
  provider: ProviderName;
  points: PointRow[];
  maxCallsPerDay: number;
  maxUsdPerDay: number;
  deny: DenyList;
  gatewayUrl: string;
  anthropicKey: SecretState;
  gatewayToken: SecretState;
  destination: string;
  /** 환경 변수 ATLAS_LLM_PROVIDER — 있으면 저장한 provider 보다 먼저 적용(destination·consentValid 도 이 기준) */
  envProvider?: ProviderName;
  /** 수집 뒤 여정 설명(L9) 자동 생성 — 한 번에 만드는 여정 수(기본 20) */
  journeyAutoLimit: number;
  /** 같은 입력으로 이만큼 실패한 여정은 입력이 바뀔 때까지 자동 생성에서 건너뜀(기본 3) */
  journeyRetryLimit: number;
  /** AI 출력 언어 — 환경 변수 ATLAS_OUTPUT_LANG, 없으면 저장값, 없으면(설정 전 작업 공간) ko */
  outputLanguage: OutputLanguage;
  /** 이 작업 공간이 고른 값(환경 변수 제외) — 설정 폼이 고치는 값 */
  outputLanguageSetting: OutputLanguage;
  outputLanguageSource: "env" | "stored" | "default";
  /** 환경 변수 ATLAS_OUTPUT_LANG — 있으면 저장값보다 먼저 적용 */
  envOutputLanguage?: OutputLanguage;
  consent: Consent | null;
  consentValid: boolean;
  today: { calls: number; costUsd: number };
}

export interface LlmSettingsInput {
  provider: ProviderName;
  points: Array<Pick<PointRow, "point" | "model" | "enabled">>;
  maxCallsPerDay: number;
  maxUsdPerDay: number;
  deny: DenyList;
  gatewayUrl: string;
  /** 빼면 저장된 값 유지 */
  journeyAutoLimit?: number;
  /** 빼면 저장된 값 유지 */
  journeyRetryLimit?: number;
  /** 빼면 저장된 값 유지 */
  outputLanguage?: OutputLanguage;
  anthropicApiKey?: string;
  clearAnthropicKey?: boolean;
}

export interface ProviderInfo {
  name: ProviderName;
  label: string;
  destination: string;
  termsUrl?: string;
  note: string;
  available: boolean;
  reason?: string;
}

export interface LlmStatus {
  providers: ProviderInfo[];
  claudeCli: { installed: boolean; version?: string; loggedIn: boolean; authMethod?: string; subscription?: string; error?: string; errorCode?: "not_found" | "unreadable" | "signed_out" };
  /** 환경 변수 ATLAS_LLM_PROVIDER(있을 때만) */
  envProvider?: ProviderName;
}

/** 실제로 쓰는 공급자: 환경 변수 ATLAS_LLM_PROVIDER 가 작업 공간 설정을 이긴다. */
export function effectiveProvider(s: Pick<LlmSettings, "provider" | "envProvider">): ProviderName {
  return s.envProvider ?? s.provider;
}

export interface EgressPreview {
  point: string;
  provider: string;
  model: string;
  destination: string;
  enabled: boolean;
  evidence: number;
  refused: Array<{ evidenceId: string; reason: string }>;
  bytes: number;
  estInputTokens: number;
  estOutputTokens: number;
  estCostUsd: number;
  sources: Array<{ kind: string; count: number; ratio: number }>;
  samples: Array<{ evidenceId: string; kind: string; label: string; text: string; masked: number }>;
  redactions: Record<string, number>;
  consentValid: boolean;
  /** 켜져 있고 Opus 모델을 쓰는 모든 지점 — 동의하면 이것도 함께 보낸다(질문 답변 L6·영향 설명 L7 등). */
  costlyPoints?: Array<{ point: string; model: string }>;
}

export interface EgressRow {
  id: number;
  at: string;
  point: string;
  provider: string;
  model: string;
  destination: string;
  evidenceIds: string[];
  bytes: number;
  redactions: { total: number };
  payloadSha256: string;
  ok: boolean;
  error?: string;
  inputTokens: number;
  outputTokens: number;
  costUsd: number;
}

export interface ExportSettings {
  punisherUrl: string;
  includeDecision: boolean;
  atlasUrl: string;
}

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}`;

export const settingsKeys = {
  llm: (ws: string) => ["workspaces", ws, "settings", "llm"] as const,
  egress: (ws: string, from: string, to: string) => ["workspaces", ws, "egress", from, to] as const,
  exportSettings: (ws: string) => ["workspaces", ws, "export", "settings"] as const,
  status: ["llm", "status"] as const,
};

export function useLlmSettings(ws: string) {
  return useQuery({ queryKey: settingsKeys.llm(ws), queryFn: () => apiFetch<LlmSettings>(`${wsPath(ws)}/settings/llm`) });
}

/** AI 버튼이 쓰는 지점(서버 internal/narrate 의 Point) */
export const AI_POINT = { rules: "L2", story: "L9", features: "L10", explain: "L12" } as const;

/**
 * 이 AI 지점이 꺼져 있나 — 판단은 서버(지점의 `sends`)가 하고 화면은 그대로 따른다.
 * 아직 못 읽었거나 읽지 못하면 false(버튼을 막지 않는다 — 누르면 서버가 까닭을 돌려준다). 읽기 전용 사본은 묻지 않는다.
 */
export function useAiPointOff(ws: string, point: string, ask = true): boolean {
  const settings = useQuery({ queryKey: settingsKeys.llm(ws), queryFn: () => apiFetch<LlmSettings>(`${wsPath(ws)}/settings/llm`), enabled: ask && ws !== "" });
  const row = settings.data?.points.find((p) => p.point === point);
  return row !== undefined && row.sends !== true;
}

export function useLlmStatus() {
  return useQuery({ queryKey: settingsKeys.status, queryFn: () => apiFetch<LlmStatus>("/llm/status"), staleTime: 60_000 });
}

export function useSaveLlmSettings(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: LlmSettingsInput) => apiFetch<LlmSettings>(`${wsPath(ws)}/settings/llm`, { method: "PUT", json: input }),
    onSuccess: (data) => client.setQueryData(settingsKeys.llm(ws), data),
  });
}

export function usePreview(ws: string) {
  return useMutation({
    mutationFn: (point: string) => apiFetch<EgressPreview>(`${wsPath(ws)}/egress/preview`, { method: "POST", json: { point } }),
  });
}

/** 동의(give) 또는 철회(revoke) 뒤 설정을 다시 읽는다. */
export function useConsent(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (action: "give" | "revoke") => action === "give"
      ? apiFetch<Consent>(`${wsPath(ws)}/egress/consent`, { method: "POST", json: { by: "local-user" } })
      : apiFetch<undefined>(`${wsPath(ws)}/egress/consent`, { method: "DELETE" }),
    onSuccess: () => client.invalidateQueries({ queryKey: settingsKeys.llm(ws) }),
  });
}

export function useTestCall(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<{ text: string; model: string }>(`${wsPath(ws)}/settings/llm/test`, { method: "POST" }),
    onSettled: () => client.invalidateQueries({ queryKey: ["workspaces", ws] }),
  });
}

export function useEgressLog(ws: string, from: string, to: string) {
  const q = new URLSearchParams({ from, to }).toString();
  return useQuery({
    queryKey: settingsKeys.egress(ws, from, to),
    queryFn: async () => (await apiFetch<{ rows: EgressRow[] | null }>(`${wsPath(ws)}/egress?${q}`)).rows ?? [],
  });
}

/** 내려받기 주소(브라우저가 직접 연다 — 단독판 /v1, Witems /apps-api/atlas/v1). */
export function downloadUrl(ws: string, path: string): string {
  return `${apiBase()}${wsPath(ws)}${path}`;
}

export function useExportSettings(ws: string) {
  return useQuery({ queryKey: settingsKeys.exportSettings(ws), queryFn: () => apiFetch<ExportSettings>(`${wsPath(ws)}/export/settings`) });
}

export function useSaveExportSettings(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: ExportSettings) => apiFetch<ExportSettings>(`${wsPath(ws)}/export/settings`, { method: "PUT", json: input }),
    onSuccess: (data) => client.setQueryData(settingsKeys.exportSettings(ws), data),
  });
}

export function useSendToPunisher(ws: string) {
  return useMutation({
    mutationFn: () => apiFetch<{ sent: number; unchanged: number; staleSynced: number; failed: unknown[] | null }>(`${wsPath(ws)}/export/punisher`, { method: "POST" }),
  });
}

export function useDeleteWorkspace() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (ws: string) => apiFetch<undefined>(wsPath(ws), { method: "DELETE" }),
    onSuccess: () => client.invalidateQueries({ queryKey: ["workspaces"] }),
  });
}
