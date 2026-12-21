// Typed fetch for the atlas server ("/v1" standalone, "/apps-api/atlas/v1" in Witems).
// Error body: {"error": {code, message}} (docs/API-ERRORS.md — message is English for developers,
// the screen words come from code). The old {"error": "message"} is still read.
import { apiBase } from "@/src/shared/config/runtime";
import { t, type MessageKey } from "@/src/shared/i18n";

export class ApiError extends Error {
  readonly status: number;
  readonly code: string;
  /** error.params — 화면 문장에 넣을 값(예: 경로·환경변수 이름). 서버 message 는 영어라 화면은 code + params 로 문장을 만든다. */
  readonly params: Record<string, string>;

  constructor(status: number, code: string, message: string, params: Record<string, string> = {}) {
    super(message);
    this.name = "ApiError";
    this.status = status;
    this.code = code;
    this.params = params;
  }
}

async function parseError(res: Response): Promise<ApiError> {
  let body: unknown;
  try {
    body = await res.json();
  } catch (err) {
    // 본문이 JSON 이 아니면(프록시 오류 페이지 등) 상태 코드만으로 알린다
    console.warn("atlas: error body is not JSON", res.status, err);
  }
  return errorFromBody(res.status, body);
}

/** 오류 본문(JSON 으로 읽은 것)을 ApiError 로 — fetch 를 직접 쓰는 곳(묻기 스트림·가져오기)도 쓴다. */
export function errorFromBody(status: number, body: unknown): ApiError {
  const raw = body !== null && typeof body === "object" ? (body as { error?: unknown }).error : undefined;
  if (typeof raw === "string") { return new ApiError(status, "HTTP_ERROR", raw); }
  const obj = raw !== null && typeof raw === "object" ? (raw as { code?: string; message?: string; params?: Record<string, string> }) : {};
  return new ApiError(status, obj.code ?? "HTTP_ERROR", obj.message ?? `HTTP ${status}`, obj.params);
}

/** 글 본문(마크다운 내보내기)의 오류 — 서버는 JSON 오류를 주므로 읽을 수 있으면 읽는다. */
export function errorFromText(status: number, text: string): ApiError {
  try {
    return errorFromBody(status, JSON.parse(text) as unknown);
  } catch {
    return new ApiError(status, "HTTP_ERROR", text || `HTTP ${status}`);
  }
}

export interface ApiInit extends Omit<RequestInit, "body"> {
  json?: unknown;
}

/** Calls `{apiBase}{path}` and returns parsed JSON (undefined for 204). */
export async function apiFetch<T>(path: string, init: ApiInit = {}): Promise<T> {
  const { json, headers, ...rest } = init;
  const res = await fetch(`${apiBase()}${path}`, {
    ...rest,
    headers: {
      Accept: "application/json",
      ...(json !== undefined ? { "Content-Type": "application/json" } : {}),
      ...headers,
    },
    body: json !== undefined ? JSON.stringify(json) : undefined,
  });
  if (!res.ok) { throw await parseError(res); }
  if (res.status === 204) { return undefined as T; }
  return (await res.json()) as T;
}

/** Server error codes with their own screen text (dictionary keys common.error.code.<CODE>, docs/API-ERRORS.md). */
const CODE_KEYS = new Set([
  "STANDALONE_ONLY", "READ_ONLY", "FULL_COPY_READ_ONLY", "NO_REPOSITORY", "NOT_FULL_COPY", "PAUSED", "COLLECT_BUSY", "PUBLISH_BUSY",
  "MAC_LINK_MISSING", "COLLECTOR_TOKEN", "LLM_REQUIRED", "EXPORT_NO_TARGET", "EXPORT_NOT_ELIGIBLE", "HINT_DISMISS_ONLY",
  "INVALID_ITEMS", "GEN_NO_STEPS", "DISK_FULL", "NOT_GIT_REPO", "ENV_VAR_EMPTY", "LLM_DISABLED", "CORE_FLOW_FULL",
]);

/** The error text a person sees (code table → status rules: 401 sign in, 403 owner only, 503 sign-in server or AI provider down), in the screen language. */
export function describeError(error: unknown): string {
  if (!(error instanceof ApiError)) {
    // fetch rejects with a TypeError when the request never got an answer
    // (Chrome "Failed to fetch", Safari "Load failed") — say that, not the browser's words.
    if (error instanceof TypeError) { return t("common.error.network"); }
    return error instanceof Error && error.message ? t("common.error.failed_with", { message: error.message }) : t("common.error.failed");
  }
  if (CODE_KEYS.has(error.code)) { return t(`common.error.code.${error.code}` as MessageKey, error.params); }
  switch (error.status) {
    case 401:
      return t("common.error.401");
    case 403:
      return t("common.error.403");
    case 404:
      return t("common.error.404");
    case 429:
      return t("common.error.429");
    case 502:
      return t("common.error.502", { message: error.message }).trim();
    case 503:
      return error.message && !error.message.startsWith("HTTP ") ? error.message : t("common.error.503");
    default:
      return error.status >= 500 ? t("common.error.5xx") : error.message;
  }
}

/** 4xx 는 다시 시도해도 같으므로 한 번만, 5xx·네트워크 오류는 한 번 더. */
export function shouldRetry(failureCount: number, error: unknown): boolean {
  if (error instanceof ApiError && error.status < 500) { return false; }
  return failureCount < 1;
}
