/** 오늘 화면(재설계 §3-1 T-home)이 읽는 GET /v1/today-cards?detail=1&ws=<id> (internal/http/today.go). */
import { useQuery } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import type { JudgeItem } from "@/src/shared/api/knowledge";

export interface TodayRow {
  title: string;
  meta?: string;
  /** basePath 를 포함한 전체 경로 — 앱 안 이동에는 appPath() 로 뗀다 */
  href: string;
  tone?: "danger" | "warning";
  badge?: string;
  why?: string;
  action?: string;
  /** 맞는지 볼 것의 판단 행(앱용, atlas.md §9-3) — 있으면 행 대신 판단 행으로 그린다 */
  judge?: JudgeItem;
}

/** 오늘의 맞는지 볼 것 묶음 하나(근거 어긋남 · 근거 바뀜 · 새 규칙 · 용어 짝). */
export interface TodayGroup {
  id: string;
  title: string;
  desc: string;
  count: number;
  href: string;
  rows: TodayRow[];
  more?: { label: string; href: string };
  /** 0건일 때 한 줄("없어요") */
  empty?: string;
}

export interface TodayOnboarding {
  text: string;
  actionLabel: string;
  href: string;
  step?: number;
  of?: number;
  stepTitle?: string;
  stepText?: string;
  stepActionLabel?: string;
  stepHref?: string;
}

export type TodayCardId = "setup" | "witems-link" | "review" | "collect" | "ask" | "resume" | "changes";

export interface TodayCard {
  id: TodayCardId | (string & {});
  kind: "todo" | "read" | "study";
  title: string;
  count?: number;
  rows: TodayRow[];
  more: { label: string; href: string };
  onboarding?: TodayOnboarding;
  /** 읽기 전용 이유 한 줄(서버가 줄 때) */
  reason?: string;
  /** ISO 시각 */
  asOf: string;
  /** review 카드(앱용): 맞는지 볼 것 묶음과 자동 확인 줄 */
  groups?: TodayGroup[];
  auto?: { count: number; href: string };
}

/** 오늘 카드 — 작업 공간이 없으면 ws 없이 묻는다(서버가 첫 사용 ① 카드를 준다). 작업 공간을 만들면 같이 다시 읽힌다. */
export function useTodayCards(ws: string | null, enabled = true) {
  return useQuery({
    queryKey: ["workspaces", ws ?? "", "today-cards"] as const,
    queryFn: async () => (await apiFetch<TodayCard[] | null>(`/today-cards?detail=1${ws ? `&ws=${encodeURIComponent(ws)}` : ""}`)) ?? [],
    enabled,
  });
}

export { appPath } from "@/src/shared/lib/AppLink";

/** 첫 사용 중이면 그 카드(서버는 이때 setup 카드 하나만 준다). */
export function setupCardOf(cards: readonly TodayCard[] | undefined): TodayCard | null {
  return cards?.find((c) => c.id === "setup") ?? null;
}
