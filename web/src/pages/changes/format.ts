import { getLang, t as defaultT, type MessageKey, type Params } from "@/src/shared/i18n";
import { formatTime } from "@/src/shared/lib/format";
import type { ChangeBreak, ChangedFeature, ChangeReach, ChangeSummary, ChangeWeek } from "./api";

type Translate = (key: MessageKey, params?: Params) => string;

export const shortSha = (sha: string) => sha.slice(0, 7);

/** 목록 행 제목·화면 제목: "저장소 · 브랜치 짧은커밋" */
export function changeTitle(c: Pick<ChangeSummary, "repo" | "branch" | "commit">): string {
  return `${[c.repo, c.branch].filter(Boolean).join(" · ")} ${shortSha(c.commit)}`.trim();
}

/**
 * 목록 행 보조 줄: 커밋 n · 깨지는 변경 n · 기능 추가 n · 기능 삭제 n · 이름 변경 n · 기능 개선 n · 영향 기능 n · 시각
 * (분류 순서는 상세·주 머리와 같고, 커밋 수 말고는 0인 것을 뺀다). 첫 기록(start)은 "기준 시작…" · 시각.
 */
export function changeMeta(c: ChangeSummary, t: Translate = defaultT): string {
  const time = formatTime(c.committedAt || c.recordedAt);
  const parts = c.kind === "start" ? [t("changes.meta.start")] : [
    t("changes.meta.commits", { count: c.commitCount }),
    c.breaking > 0 ? t("changes.meta.breaking", { count: c.breaking }) : "",
    c.added > 0 ? t("changes.meta.added", { count: c.added }) : "",
    c.removed > 0 ? t("changes.meta.removed", { count: c.removed }) : "",
    c.renamed > 0 ? t("changes.meta.renamed", { count: c.renamed }) : "",
    c.changed > 0 ? t("changes.meta.changed", { count: c.changed }) : "",
    c.affected > 0 ? t("changes.meta.affected", { count: c.affected }) : "",
  ];
  return [...parts, time].filter(Boolean).join(" · ");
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

/** 주 머리의 분류 한 줄: 이름 · 그 주 수 · 앞 몇 개(title: 코드 위치) · 이름이 안 실린 나머지 수 */
export interface WeekLine { label: string; count: number; items: { text: string; title?: string }[]; rest: number }

/**
 * 주 머리의 분류 줄들 — 깨지는 변경 → 추가 → 삭제 → 이름 변경 → 개선(상세와 같은 순서), 0인 분류는 뺀다.
 * 서버는 분류마다 앞 몇 개만 이름을 실어 보내므로 나머지는 rest 로 센다.
 */
export function weekLines(w: ChangeWeek, t: Translate = defaultT): WeekLine[] {
  const h = w.highlights;
  const line = (label: MessageKey, count: number, items: WeekLine["items"]): WeekLine => ({ label: t(label), count, items, rest: Math.max(0, count - items.length) });
  const names = (list: string[] | null) => (list ?? []).map((text) => ({ text }));
  return [
    line("changes.breaking.title", w.breaking, (h.breaking ?? []).map((b) => ({ text: `${breakLabel(b, t)} ${b.to ? `${b.name} → ${b.to}` : b.name}`, title: b.line ? `${b.file}:${b.line}` : b.file }))),
    line("changes.features.added", w.added, names(h.added)),
    line("changes.features.removed", w.removed, names(h.removed)),
    line("changes.features.renamed", w.renamed, (h.renamed ?? []).map((r) => ({ text: r.prevName === r.name ? r.name : `${r.prevName} → ${r.name}` }))),
    line("changes.features.changed", w.changed, names(h.changed)),
  ].filter((l) => l.count > 0);
}

/** 분류 줄의 글: "추가 6: A, B, C, D, E 외 1" (이름이 없으면 "추가 6") */
export function weekLineText(l: WeekLine, t: Translate = defaultT): string {
  const head = t("changes.week.line", { label: l.label, count: l.count });
  if (l.items.length === 0) { return head; }
  const rest = l.rest > 0 ? ` ${t("changes.week.rest", { count: l.rest })}` : "";
  return `${head}: ${l.items.map((i) => i.text).join(", ")}${rest}`;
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

