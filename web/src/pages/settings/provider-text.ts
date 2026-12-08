import type { MessageKey, Params } from "@/src/shared/i18n";
import type { LlmStatus, ProviderInfo } from "./api";

type T = (key: MessageKey, params?: Params) => string;

/**
 * GET /v1/llm/status 의 공급자 글자(이름·안내·못 쓰는 이유)와 목적지는 서버가 한국어로 준다.
 * 화면 언어로 보이게 공급자 이름으로 사전을 찾고, 모르는 공급자·이유만 서버 글자를 그대로 쓴다.
 * 목적지는 동의가 유효한지 비교하는 값이라 서버에서 바꾸지 않고 여기서만 옮긴다.
 */
// gateway 는 사전에 두지 않는다: 이름(claude-gateway)이 공개 웹 번들에 남지 않게(QA-05, make check-public) —
// Witems 빌드에서는 서버가 주는 이름(제품 이름이라 번역하지 않음)을 그대로 쓴다.
const LABEL: Record<string, MessageKey> = {
  claudecli: "settings.ai.provider_claudecli", anthropic: "settings.ai.provider_anthropic", none: "settings.ai.provider_none",
};
const NOTE: Record<string, MessageKey> = {
  claudecli: "settings.ai.note_claudecli", anthropic: "settings.ai.note_anthropic",
  gateway: "settings.ai.note_gateway", none: "settings.ai.note_none",
};

export const providerLabel = (t: T, p: Pick<ProviderInfo, "name" | "label">) => (LABEL[p.name] ? t(LABEL[p.name]!) : p.label);
export const providerNote = (t: T, p: Pick<ProviderInfo, "name" | "note">) => (NOTE[p.name] ? t(NOTE[p.name]!) : p.note);

/** claude CLI 상태 줄: 서버 오류 글자 대신 상태(꺼짐·없음·로그인 안 됨·읽기 실패)로 고른다. */
export function cliProblem(t: T, status: Pick<LlmStatus, "claudeCli" | "envProvider">): string {
  if (status.envProvider === "none") { return t("settings.ai.env_off_short"); }
  const cli = status.claudeCli;
  if (!cli.installed) { return t("settings.ai.cli_missing"); }
  return cli.errorCode === "unreadable" ? t("settings.ai.cli_unreadable") : t("settings.ai.cli_signed_out");
}

/** 못 쓰는 이유: 서버가 정한 몇 가지 경우를 공급자로 알아본다. */
export function providerReason(t: T, p: Pick<ProviderInfo, "name" | "reason">, status: Pick<LlmStatus, "claudeCli" | "envProvider">): string | undefined {
  if (!p.reason) { return undefined; }
  if (status.envProvider === "none") { return t("settings.ai.env_off_short"); }
  if (p.name === "claudecli") { return cliProblem(t, status); }
  if (p.name === "anthropic") { return t("settings.ai.reason_key"); }
  if (p.name === "gateway") { return t("settings.ai.reason_gateway"); }
  return p.reason;
}

/** 목적지: claude CLI 경유만 문장이고, 나머지는 주소라 그대로. */
export const destinationText = (t: T, provider: string | undefined, destination: string) =>
  provider === "claudecli" && destination ? t("settings.ai.dest_claudecli") : destination;
