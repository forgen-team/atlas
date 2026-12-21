import { t } from "@/src/shared/i18n";
import { KIND_FIELDS, toExternalInput, validateExtForm, emptyExtForm } from "./extForm";
import { PLAN_KINDS, type InventoryRepo, type PlanInput, type PlanKind, type PlanSource, type PlanWorkspace } from "./collect-plan-api";

/** 종류 하나의 입력: 켜짐, 필드 문자열(extForm 과 같은 필드), 화면에 없는 설정 키(since·maxIssuesPerRun 등 — 그대로 둔다). */
export interface SourceDraft {
  on: boolean;
  fields: Record<string, string>;
  rest: Record<string, unknown>;
}

export interface PlanDraft {
  name: string;
  repos: string[];
  /** 저장소 경로 → 기준 브랜치("" 나 없음 = 지정 안 함, 변경 기록 없음) */
  repoBases: Record<string, string>;
  sources: Record<PlanKind, SourceDraft>;
}

function fieldsFromConfig(kind: PlanKind, config: Record<string, unknown>): Pick<SourceDraft, "fields" | "rest"> {
  const fields: Record<string, string> = {};
  const rest: Record<string, unknown> = { ...config };
  for (const def of KIND_FIELDS[kind]) {
    const value = config[def.key];
    delete rest[def.key];
    if (value === undefined || value === null) { continue; }
    fields[def.key] = Array.isArray(value) ? value.join(", ") : String(value);
  }
  return { fields, rest };
}

export function draftFrom(ws: PlanWorkspace): PlanDraft {
  const sources = {} as Record<PlanKind, SourceDraft>;
  for (const kind of PLAN_KINDS) {
    const chosen = ws.sources.find((s) => s.kind === kind);
    sources[kind] = chosen ? { on: true, ...fieldsFromConfig(kind, chosen.config) } : { on: false, fields: {}, rest: {} };
  }
  return { name: ws.name, repos: [...ws.repos], repoBases: { ...ws.repoBases }, sources };
}

/** 켠 종류의 필드 검증(extForm 규칙 그대로). 키는 `kind.field`, 이름은 `name`. */
export function validateDraft(draft: PlanDraft): Record<string, string> {
  const errors: Record<string, string> = {};
  const name = draft.name.trim();
  if (!name) { errors.name = t("settings.name_required"); }
  else if (/[/\n\r\t]/.test(name) || name.length > 80) { errors.name = t("settings.collect.err.name_format"); }
  for (const kind of PLAN_KINDS) {
    const s = draft.sources[kind];
    if (!s.on) { continue; }
    const found = validateExtForm({ ...emptyExtForm(kind), name: kind, fields: s.fields });
    for (const [key, message] of Object.entries(found)) { errors[`${kind}.${key}`] = message; }
  }
  return errors;
}

export function toPlanInput(draft: PlanDraft): PlanInput {
  const sources: PlanSource[] = [];
  for (const kind of PLAN_KINDS) {
    const s = draft.sources[kind];
    if (!s.on) { continue; }
    const { config } = toExternalInput({ ...emptyExtForm(kind), name: kind, fields: s.fields });
    sources.push({ kind, config: { ...s.rest, ...config } });
  }
  // 고르지 않은 저장소·비운 값은 버린다
  const repoBases: Record<string, string> = {};
  for (const path of draft.repos) {
    const branch = draft.repoBases[path]?.trim();
    if (branch) { repoBases[path] = branch; }
  }
  return { name: draft.name.trim(), repos: [...draft.repos].sort(), repoBases, sources };
}

export interface RepoGroup {
  label: string;
  repos: InventoryRepo[];
}

function parentOf(path: string): string {
  const i = path.lastIndexOf("/");
  return i <= 0 ? "/" : path.slice(0, i);
}

/** 폴더 묶음: 부모 폴더별로, 루트 아래 상대 이름(예: `repo/erp`). 검색어는 이름·경로에 맞춘다. 고른 것 중 목록에 없는 경로는 맨 끝 묶음. */
export function groupRepos(repos: InventoryRepo[], roots: string[], chosen: string[], query: string): RepoGroup[] {
  const q = query.trim().toLowerCase();
  const match = (r: InventoryRepo) => !q || r.name.toLowerCase().includes(q) || r.path.toLowerCase().includes(q);
  const label = (dir: string) => {
    const root = [...roots].sort((a, b) => b.length - a.length).find((r) => dir === r || dir.startsWith(`${r}/`));
    if (!root) { return dir; }
    const base = root.slice(root.lastIndexOf("/") + 1) || root;
    return dir === root ? base : `${base}${dir.slice(root.length)}`;
  };
  const groups = new Map<string, InventoryRepo[]>();
  for (const r of repos) {
    if (!match(r)) { continue; }
    const key = label(parentOf(r.path));
    groups.set(key, [...(groups.get(key) ?? []), r]);
  }
  const out = [...groups.entries()].sort(([a], [b]) => a.localeCompare(b)).map(([l, list]) => ({ label: l, repos: list }));
  const known = new Set(repos.map((r) => r.path));
  const missing = chosen.filter((p) => !known.has(p)).map((p) => ({ name: p.slice(p.lastIndexOf("/") + 1), path: p })).filter((r) => match(r));
  if (missing.length > 0) { out.push({ label: t("settings.collect.not_in_mac_list"), repos: missing }); }
  return out;
}

/** Bitbucket origin(`git@bitbucket.org:ws/slug.git`, `https://bitbucket.org/ws/slug(.git)`) → {workspace, slug}. */
export function bitbucketRepo(origin?: string): { workspace: string; slug: string } | null {
  const m = /bitbucket\.org[:/]([^/\s]+)\/([^/\s]+?)(?:\.git)?\/?$/i.exec(origin ?? "");
  return m ? { workspace: m[1]!, slug: m[2]! } : null;
}

/** 고른 저장소 중 Bitbucket 에 있는 것으로 PR 소스 설정을 제안한다(가장 많은 워크스페이스의 저장소만). */
export function suggestBitbucket(chosen: string[], repos: InventoryRepo[]): { workspace: string; repos: string[] } | null {
  const picked = new Set(chosen);
  const byWorkspace = new Map<string, string[]>();
  for (const r of repos) {
    const bb = picked.has(r.path) ? bitbucketRepo(r.origin) : null;
    if (bb) { byWorkspace.set(bb.workspace, [...(byWorkspace.get(bb.workspace) ?? []), bb.slug]); }
  }
  const best = [...byWorkspace.entries()].sort((a, b) => b[1].length - a[1].length)[0];
  return best ? { workspace: best[0], repos: [...new Set(best[1])].sort() } : null;
}

export interface RepoRow {
  name: string;
  path: string;
  /** 폴더 · 브랜치 (맥 목록에 없으면 "맥 목록에 없음") */
  meta: string;
}

/** 저장소 체크 목록(재설계 §3-6): 검색어에 맞는 것만, 고른 것 먼저, 그 안에서는 이름순. 고른 것 중 맥 목록에 없는 경로도 보인다. */
export function orderRepos(repos: InventoryRepo[], roots: string[], chosen: string[], query: string): RepoRow[] {
  const picked = new Set(chosen);
  const rows: RepoRow[] = groupRepos(repos, roots, chosen, query).flatMap((g) => g.repos.map((r) => ({
    name: r.name,
    path: r.path,
    meta: [g.label, r.branch].filter(Boolean).join(" · "),
  })));
  return rows.sort((a, b) => Number(picked.has(b.path)) - Number(picked.has(a.path)) || a.name.localeCompare(b.name));
}

/** 기준 브랜치 고르기 목록: 기본 브랜치 먼저, 그다음 받은 브랜치(origin/ 을 떼고 중복 없이). 고른 값이 목록에 없으면 그것도 둔다. */
export function baseBranchOptions(repo: Pick<InventoryRepo, "branches" | "defaultBranch"> | undefined, current = ""): string[] {
  const names = (repo?.branches ?? []).map((b) => b.replace(/^origin\//, "").trim()).filter((b) => b && b !== "HEAD");
  const first = repo?.defaultBranch?.replace(/^origin\//, "").trim();
  // 기본 브랜치 다음은 흔히 기준이 되는 이름(develop·main·master·release/*), 그다음 받은 순서(최근순) 그대로
  const common = (b: string) => (/^(develop|main|master)$/.test(b) ? 0 : b.startsWith("release/") ? 1 : 2);
  const rest = names.map((b, i) => ({ b, i })).sort((x, y) => common(x.b) - common(y.b) || x.i - y.i).map((x) => x.b);
  return [...new Set([...(first ? [first] : []), ...rest, ...(current ? [current] : [])])];
}

/** 외부 소스 행의 한 줄 요약 — 채운 필드 값들(예: "PM, ERP · 2026-08-26"). */
export function sourceSummary(kind: PlanKind, s: SourceDraft): string {
  return KIND_FIELDS[kind].map((def) => (s.fields[def.key] ?? "").trim()).filter(Boolean).join(" · ");
}
