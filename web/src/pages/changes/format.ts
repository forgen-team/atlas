import { getLang, t as defaultT, type MessageKey, type Params } from "@/src/shared/i18n";
import type { ChangeBreak, ChangedFeature, ChangeReach, ChangeSummary, ChangeUser, ChangeWeek } from "./api";

type Translate = (key: MessageKey, params?: Params) => string;

export const shortSha = (sha: string) => sha.slice(0, 7);

/** 목록 행 제목·화면 제목: "저장소 · 브랜치 짧은커밋" */
export function changeTitle(c: Pick<ChangeSummary, "repo" | "branch" | "commit">): string {
  return `${[c.repo, c.branch].filter(Boolean).join(" · ")} ${shortSha(c.commit)}`.trim();
}

/** 경로의 파일 이름만 */
export const fileName = (path: string) => path.slice(path.lastIndexOf("/") + 1) || path;

/**
 * 목록에 함께 보이는 파일들의 짧은 이름: 파일 이름만, 이름이 겹치면 겹치는 것끼리 갈리는 데까지 위 폴더를 붙인다
 * ("routes/a.ts" · "admin/routes/a.ts"). "저장소:경로" 면 저장소가 맨 위 폴더다.
 */
export function shortPaths(files: string[]): string[] {
  const parts = files.map((f) => f.replace(":", "/").split("/").filter(Boolean));
  const depth = files.map(() => 1);
  const label = (i: number) => parts[i]!.slice(-depth[i]!).join("/");
  for (let round = 0; round < 64; round++) {
    const seen = new Map<string, number[]>();
    files.forEach((_, i) => { const l = label(i); seen.set(l, [...(seen.get(l) ?? []), i]); });
    let grew = false;
    for (const same of seen.values()) {
      if (same.length < 2 || new Set(same.map((i) => files[i])).size < 2) { continue; }
      for (const i of same) {
        if (depth[i]! < parts[i]!.length) { depth[i]! += 1; grew = true; }
      }
    }
    if (!grew) { break; }
  }
  return files.map((_, i) => label(i));
}

/** 개선 항목: 바뀐 심볼이 똑같은 기능들은 한 항목(이름들 · 파일 합침 · 바뀐 코드와 영향은 한 번) */
export interface ChangedGroup { features: ChangedFeature[]; head: ChangedFeature; files: string[] }

export function groupChanged(list: ChangedFeature[]): ChangedGroup[] {
  const groups = new Map<string, ChangedGroup>();
  list.forEach((f, i) => {
    const symbols = f.symbols ?? [];
    // 바뀐 심볼이 없는 기능은 묶지 않는다
    const key = symbols.length === 0 ? `#${i}` : JSON.stringify([symbols.map((s) => `${s.file}#${s.name}#${s.line ?? 0}`).sort(), f.moreSymbols ?? 0]);
    const g = groups.get(key);
    if (g) {
      g.features.push(f);
      for (const file of f.files ?? []) { if (!g.files.includes(file)) { g.files.push(file); } }
      return;
    }
    groups.set(key, { features: [f], head: f, files: [...(f.files ?? [])] });
  });
  return [...groups.values()];
}

/** "저장소:경로" 의 경로 */
export const pathOf = (file: string) => file.slice(file.indexOf(":") + 1);

/** 코드 위치 "경로:줄"(줄이 없으면 경로) */
export const place = (file: string, line?: number) => (line ? `${pathOf(file)}:${line}` : pathOf(file));

/** "2026-12-21" → "12월 21일" · "Dec 21" (화면 언어) */
function day(iso: string): string {
  const [y, m, d] = iso.split("-").map(Number);
  if (!y || !m || !d) { return iso; }
  return new Date(Date.UTC(y, m - 1, d)).toLocaleDateString(getLang() === "en" ? "en-US" : "ko-KR", { month: "short", day: "numeric", timeZone: "UTC" });
}

/** 주 머리: "12월 21일 – 12월 27일" */
export function weekRange(w: Pick<ChangeWeek, "start" | "end">, t: Translate = defaultT): string {
  return t("changes.week.range", { start: day(w.start), end: day(w.end) });
}

/** 목록 행의 때: "12/21 14:43"(커밋 시각, 없으면 기록 시각 — 24시간제) */
export function rowTime(c: Pick<ChangeSummary, "committedAt" | "recordedAt">): string {
  const d = new Date(c.committedAt || c.recordedAt);
  if (Number.isNaN(d.getTime())) { return ""; }
  const two = (n: number) => String(n).padStart(2, "0");
  return `${d.getMonth() + 1}/${d.getDate()} ${two(d.getHours())}:${two(d.getMinutes())}`;
}

/** 깨지는 변경의 판정: 아직 쓰는 곳이 있으면 fix(고쳐야 함), 찾아봤는데 아직 쓰는 곳이 없으면 none(영향 없음), 못 찾아봤으면 unchecked */
export type BreakVerdict = "fix" | "none" | "unchecked";

export function breakVerdict(b: ChangeBreak): BreakVerdict {
  if ((b.still ?? 0) > 0) { return "fix"; }
  return b.checked ? "none" : "unchecked";
}

/**
 * 아직 쓰는 곳 한 줄의 결과 — 코드 줄(text)이 있을 때만: 라우트는 없는(바뀐) 경로를 부름, 내보낸 이름은 import 면 빌드가 깨짐·호출이면 없는 이름을 부름,
 * 표·칼럼은 그걸 쓰는 쿼리가 실패.
 */
export function userResult(b: ChangeBreak, u: ChangeUser, t: Translate = defaultT): string {
  if (!u.still || !u.text) { return ""; }
  if (b.kind === "route") { return t(b.change === "renamed" ? "changes.result.route_moved" : "changes.result.route"); }
  if (b.kind === "export") { return t(u.via === "import" ? "changes.result.import" : "changes.result.call"); }
  return t(b.kind === "column" ? "changes.result.column" : "changes.result.table");
}

const BREAK_KIND: Record<ChangeBreak["kind"], MessageKey> = {
  route: "changes.breaking.kind.route",
  table: "changes.breaking.kind.table",
  column: "changes.breaking.kind.column",
  export: "changes.breaking.kind.export",
};

/** 깨지는 변경 한 줄의 앞: "라우트 삭제" · "칼럼 이름 바뀜" */
export function breakLabel(b: ChangeBreak, t: Translate = defaultT): string {
  return `${t(BREAK_KIND[b.kind])} ${t(b.change === "renamed" ? "changes.breaking.renamed" : "changes.breaking.removed")}`;
}

/** 이어지는 방식: import → 가져다 씀, 호출 두 가지 → 호출, http → API 호출, db·db_shared → 같은 표 사용 */
export function viaLabel(via: string, t: Translate = defaultT): string {
  if (via === "import") { return t("changes.via.import"); }
  if (via.startsWith("call")) { return t("changes.via.call"); }
  if (via === "http") { return t("changes.via.http"); }
  if (via.startsWith("db")) { return t("changes.via.db"); }
  if (via === "submodule") { return t("changes.via.submodule"); }
  return via;
}

/** 영향 받을 수 있는 곳의 뒷말: "호출 · createOrder 사용" · "가져다 씀 · api 거쳐 createOrder 사용" */
export function reachHow(r: ChangeReach, t: Translate = defaultT): string {
  const uses = r.through ? t("changes.reach.through", { from: r.from, through: r.through }) : t("changes.reach.uses", { from: r.from });
  return `${viaLabel(r.via, t)} · ${uses}`;
}


/** 목록 행의 릴리즈 이름: 브랜치는 마지막 조각만(release/20261221 → 20261221), 태그는 그대로. 전체 이름은 title·상세 머리에 */
export function releaseShort(name: string): string {
  return name.slice(name.lastIndexOf("/") + 1) || name;
}
