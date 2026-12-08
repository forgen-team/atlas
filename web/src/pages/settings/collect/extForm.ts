import type { ExternalKind, ExternalSourceInput } from "@/src/shared/api/types";
import { t, type MessageKey } from "@/src/shared/i18n";

/** 외부 소스 폼의 kind 별 필드(설계 §5.2, API `POST …/sources/ext` 의 config). list 는 쉼표로 나눈 배열로 보낸다. */
export interface FieldDef {
  key: string;
  /** 화면 이름(사전 키) — 그릴 때 t() */
  label: MessageKey;
  required?: boolean;
  list?: boolean;
  type?: "text" | "url" | "email" | "date";
  /** 예시 값(식별자·주소라 번역하지 않음). 글말 예시는 placeholderKey */
  placeholder?: string;
  placeholderKey?: MessageKey;
}

/** 종류 이름(제품 이름) + 어떻게 읽는지(`Claude 연결`·`gh 로그인`)만 화면 언어로. */
const KIND_NAMES: Record<ExternalKind, [string, MessageKey?]> = {
  bitbucket: ["Bitbucket"],
  github: ["GitHub"],
  jira: ["Jira"],
  confluence: ["Confluence"],
  slack: ["Slack"],
  notion: ["Notion"],
  "jira-claude": ["Jira", "settings.collect.via_claude"],
  "confluence-claude": ["Confluence", "settings.collect.via_claude"],
  "slack-claude": ["Slack", "settings.collect.via_claude"],
  "notion-claude": ["Notion", "settings.collect.via_claude"],
  "bitbucket-claude": ["Bitbucket PR", "settings.collect.via_claude"],
  "github-gh": ["GitHub", "settings.collect.gh_login"],
};

/** 외부 소스 종류의 화면 이름(예: "Jira (Claude 연결)"). */
export function kindName(kind: ExternalKind): string {
  const [name, how] = KIND_NAMES[kind] ?? [kind];
  return how ? t(how, { name }) : name;
}

/** 필드의 예시 값(글말 예시는 화면 언어로). */
export const fieldPlaceholder = (def: FieldDef): string | undefined => (def.placeholderKey ? t(def.placeholderKey) : def.placeholder);

/** `-claude` 종류는 Claude 에 연결된 커넥터로, github-gh 는 이 맥의 gh 로그인으로 토큰 없이 읽는다(서버의 NeedsToken 과 같은 규칙). */
export const needsToken = (kind: ExternalKind): boolean => !kind.endsWith("-claude") && kind !== "github-gh";

/** 토큰 없는 종류의 안내 한 줄. */
export const noTokenNotice = (kind: ExternalKind): string => t(kind === "github-gh" ? "settings.collect.gh_notice" : "settings.collect.claude_notice");

/** 환경변수 이름 칸의 예시. */
export const envPlaceholder = (kind: ExternalKind): string => (kind === "github" ? "GITHUB_TOKEN" : "JIRA_TOKEN");

export const EXTERNAL_KINDS = Object.keys(KIND_NAMES) as ExternalKind[];

const SITE: FieldDef = { key: "site", label: "settings.collect.field.site", required: true, type: "url", placeholder: "https://company.atlassian.net" };
const SITE_OPTIONAL: FieldDef = { key: "site", label: "settings.collect.field.site_optional", type: "url", placeholder: "https://company.atlassian.net" };
const SINCE: FieldDef = { key: "since", label: "settings.collect.field.since", type: "date" };
const GH_BASE: FieldDef = { key: "base_url", label: "settings.collect.field.base_url", type: "url", placeholder: "https://github.com" };
const EMAIL: FieldDef = { key: "email", label: "settings.collect.field.email", required: true, type: "email", placeholder: "me@example.com" };

export const KIND_FIELDS: Record<ExternalKind, FieldDef[]> = {
  bitbucket: [
    { key: "workspace", label: "settings.collect.field.bb_workspace", required: true, placeholder: "acme" },
    { key: "repos", label: "settings.collect.field.repos_all", list: true, placeholder: "api, web" },
  ],
  github: [
    { key: "repos", label: "settings.collect.field.gh_repos_origin", list: true, placeholder: "acme/api, acme/web" },
    GH_BASE,
  ],
  jira: [SITE, EMAIL, { key: "projects", label: "settings.collect.field.projects", required: true, list: true, placeholder: "PROJ, OPS" }],
  confluence: [SITE, EMAIL, { key: "spaces", label: "settings.collect.field.spaces", required: true, list: true, placeholder: "DEV" }],
  slack: [{ key: "channels", label: "settings.collect.field.channels", required: true, list: true, placeholder: "#dev, #incident" }],
  notion: [],
  "jira-claude": [{ key: "projects", label: "settings.collect.field.projects", required: true, list: true, placeholder: "PROJ, OPS" }, SITE_OPTIONAL, SINCE],
  "confluence-claude": [{ key: "spaces", label: "settings.collect.field.spaces", required: true, list: true, placeholder: "DEV" }, SITE_OPTIONAL, SINCE],
  "slack-claude": [{ key: "channels", label: "settings.collect.field.channel_ids", required: true, list: true, placeholder: "C0123456789, C0456789012" }, SINCE],
  // pages·queries 는 둘 중 하나만 있으면 된다(validateExtForm).
  "notion-claude": [
    { key: "pages", label: "settings.collect.field.pages", list: true, placeholder: "https://www.notion.so/…" },
    { key: "queries", label: "settings.collect.field.queries", list: true, placeholderKey: "settings.collect.field.queries_placeholder" },
  ],
  "bitbucket-claude": [
    { key: "workspace", label: "settings.collect.field.bb_workspace", required: true, placeholder: "acme" },
    { key: "repos", label: "settings.collect.field.repos", required: true, list: true, placeholder: "api, web" },
    SINCE,
  ],
  "github-gh": [
    { key: "repos", label: "settings.collect.field.gh_repos", required: true, list: true, placeholder: "acme/api, acme/web" },
    GH_BASE,
    SINCE,
  ],
};

export interface ExtFormValues {
  kind: ExternalKind;
  name: string;
  fields: Record<string, string>;
  secretMode: "token" | "envVar";
  token: string;
  envVar: string;
}

export const emptyExtForm = (kind: ExternalKind = "bitbucket"): ExtFormValues => ({ kind, name: "", fields: {}, secretMode: "token", token: "", envVar: "" });

function splitList(value: string): string[] {
  return value.split(/[,\n]/).map((part) => part.trim().replace(/^#/, "")).filter(Boolean);
}

const ENV_NAME = /^[A-Za-z_][A-Za-z0-9_]*$/;

function fieldError(def: FieldDef, raw: string): string | null {
  const value = raw.trim();
  if (!value || (def.list && splitList(value).length === 0)) { return def.required ? t("settings.collect.err.required") : null; }
  if (def.type === "url" && !/^https:\/\/[^\s/]+/.test(value)) { return t("settings.collect.err.url"); }
  if (def.type === "date" && !/^\d{4}-\d{2}-\d{2}$/.test(value)) { return t("settings.collect.err.date"); }
  if (def.type === "email" && !/^[^\s@]+@[^\s@]+$/.test(value)) { return t("settings.collect.err.email"); }
  return null;
}

/** 입력 검증 — 키(name·필드 key·token·envVar)별 오류 문구. 비어 있으면 보낼 수 있다. */
export function validateExtForm(values: ExtFormValues): Record<string, string> {
  const errors: Record<string, string> = {};
  if (!values.name.trim()) { errors.name = t("settings.name_required"); }
  for (const def of KIND_FIELDS[values.kind]) {
    const message = fieldError(def, values.fields[def.key] ?? "");
    if (message) { errors[def.key] = message; }
  }
  if ((values.kind === "github" || values.kind === "github-gh") && !errors.repos
    && splitList(values.fields.repos ?? "").some((repo) => !/^[\w.-]+\/[\w.-]+$/.test(repo))) {
    errors.repos = t("settings.collect.err.repo_format");
  }
  if (values.kind === "notion-claude" && !errors.pages && !errors.queries
    && splitList(values.fields.pages ?? "").length === 0 && splitList(values.fields.queries ?? "").length === 0) {
    errors.pages = t("settings.collect.err.notion");
  }
  if (!needsToken(values.kind)) { return errors; }
  if (values.secretMode === "token" && !values.token.trim()) { errors.token = t("settings.collect.err.token"); }
  if (values.secretMode === "envVar" && !ENV_NAME.test(values.envVar.trim())) { errors.envVar = t("settings.collect.err.env"); }
  return errors;
}

/** 검증을 통과한 값 → API 본문. 토큰과 환경변수 중 고른 쪽 하나만 보낸다. */
export function toExternalInput(values: ExtFormValues): ExternalSourceInput {
  const config: Record<string, unknown> = {};
  for (const def of KIND_FIELDS[values.kind]) {
    const value = (values.fields[def.key] ?? "").trim();
    if (!value) { continue; }
    config[def.key] = def.list ? splitList(value) : def.type === "url" ? value.replace(/\/+$/, "") : value;
  }
  if (!needsToken(values.kind)) { return { kind: values.kind, name: values.name.trim(), config }; }
  const secret = values.secretMode === "token" ? { token: values.token.trim() } : { envVar: values.envVar.trim() };
  return { kind: values.kind, name: values.name.trim(), config, ...secret };
}
