/**
 * 섹션 3개(manifest nav.items 와 같은 이름·순서)와 경로별 화면 제목.
 * - 기능: 답 /answers 도 같은 화면(결정 17 — 묻기는 기능 화면 안에 둔다).
 * - 변경 영향 `/impact`(2026-12-09 오너: 자연어로 묻는 변경 영향): 질문·최근 질문, 스레드 `/impact/threads/:id`, 결과 `/impact/runs/:id`.
 * - 변경 기록 `/changes`(2026-12-17 오너: 기준 브랜치가 바뀔 때마다 기능 단위로 뭐가 바뀌고 무엇이 영향 받는지): 주 목록 + 그 주의 릴리즈 노트 `/changes?w=YYYY-MM-DD`(2026-12-22).
 * Witems 셸 주소도 앱 경로 그대로다(/apps/atlas/answers/…, 셸 계약 D8) — 셸이 nav.items 의 match 로 현재 섹션을 고른다.
 * 설정(/settings…)·운영(/ops…)은 섹션이 아니다.
 */
import { t, type MessageKey } from "@/src/shared/i18n";

export type SectionId = "features" | "impact" | "changes";

export interface Section {
  id: SectionId;
  label: string;
  /** 앱 안 경로(그 섹션의 처음 화면) */
  path: string;
}

export const SECTIONS: readonly Section[] = [
  { id: "features", get label() { return t("app.section.features"); }, path: "/" },
  { id: "impact", get label() { return t("app.section.impact"); }, path: "/impact" },
  { id: "changes", get label() { return t("app.section.changes"); }, path: "/changes" },
];

export function underPath(pathname: string, base: string): boolean {
  return pathname === base || pathname.startsWith(`${base}/`);
}

/** 경로가 속한 섹션(설정·운영 등 섹션 밖 화면은 null). "/"·"/features/…"·기능 지도 "/map" 은 기능(시안 v2). */
export function sectionOf(pathname: string): Section | null {
  if (pathname === "/" || pathname.startsWith("/features/") || underPath(pathname, "/answers") || pathname === "/map") { return SECTIONS[0] ?? null; }
  return SECTIONS.find((s) => s.path !== "/" && underPath(pathname, s.path)) ?? null;
}

/** 섹션의 처음 화면인가 — 작업 공간 배지는 여기에만 둔다(시안 v2: 기능·묻기). 변경 기록의 주 하나는 `/changes?w=`(같은 화면), 예전 `/changes/:id` 는 그 주로 넘어가는 동안도 같은 화면. */
export function isSectionRoot(pathname: string): boolean {
  return SECTIONS.some((s) => s.path === pathname) || pathname.startsWith("/changes/");
}

/** 설정 허브 "/settings" 는 정확히 그 경로일 때만 — 없는 하위 경로(공개판 /settings/export 등)는 "찾을 수 없음"(r4 B3 S26) */
const EXACT_TITLES = new Set(["/settings", "/map"]);
const OTHER_TITLES: Array<[string, MessageKey]> = [
  ["/map", "features.map.title"], // 기능 지도(기능 섹션 안) — 옛 /map/* 는 여전히 없는 주소
  ["/settings/collect", "app.title.collect"],
  ["/settings/noise", "app.title.noise"],
  ["/settings/users", "app.title.users"],
  ["/settings/ai", "app.title.ai"],
  ...(__PUNISHER__ ? [["/settings/export", "app.title.export"] as [string, MessageKey]] : []),
  ["/settings", "app.title.settings"],
  ...(__WITEMS__ ? [["/ops/eval", "app.title.eval"] as [string, MessageKey]] : []),
];

/** 화면 제목(단독판 머리줄 h1, Witems 셸 제목). 대상·대화·작업 공간처럼 구체적인 제목은 화면이 useScreenTitle 로 덮는다. */
export function titleFor(pathname: string): string {
  const other = OTHER_TITLES.find(([base]) => (EXACT_TITLES.has(base) ? pathname === base || pathname === `${base}/` : underPath(pathname, base)));
  if (other) { return t(other[1]); }
  return sectionOf(pathname)?.label ?? t("app.title.not_found");
}

/** 브라우저 탭 제목: `제목 · atlas`. 제목에 이미 atlas 가 있으면(atlas settings) 한 번만 쓴다(oss-r5 S3). */
export function tabTitle(title: string): string {
  return /\batlas\b/i.test(title) ? title : `${title} · atlas`;
}

/** 단독판 ← (정책 20 §2·§5 "더 깊은 경로는 ←", 단독판은 Page back). 셸 안에서는 셸이 ← 를 그린다(D8). */
export interface BackLink {
  href: string;
  label: string;
}

/** 경로의 위 단계: 설정 하위 → 설정, 작업 공간 → 수집, 기능 페이지·기능 지도·답 → 기능, 질문에서 연 영향 결과 → 그 질문, 영향 결과·질문 → 변경 영향, 평가 실행 → 평가. 섹션 처음 화면(변경 기록 하나 포함)·설정 허브는 없음. */
export function backFor(pathname: string, search = ""): BackLink | null {
  if (pathname.startsWith("/settings/collect/")) { return { href: "/settings/collect", label: t("app.title.collect") }; }
  if (pathname.startsWith("/settings/")) { return { href: "/settings", label: t("app.title.settings") }; }
  if (pathname.startsWith("/features/") || pathname === "/map") { return { href: "/", label: t("app.section.features") }; }
  if (underPath(pathname, "/answers")) { return { href: "/", label: t("app.section.features") }; }
  const thread = pathname.startsWith("/impact/runs/") ? new URLSearchParams(search).get("thread") : null;
  if (thread) { return { href: `/impact/threads/${encodeURIComponent(thread)}`, label: t("app.back.impact_thread") }; }
  if (pathname.startsWith("/impact/")) { return { href: "/impact", label: t("app.section.impact") }; }
  if (__WITEMS__ && pathname === "/ops/eval" && new URLSearchParams(search).has("run")) { return { href: "/ops/eval", label: t("app.title.eval") }; }
  return null;
}
