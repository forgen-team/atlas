import { getLang, tIn, type Lang } from "@/src/shared/i18n";

/**
 * 사람 정보의 기준 기간("90d"·"365d"·"all") → 화면 말("최근 90일"·"전체 기간").
 * 기능 페이지의 "알릴 사람"과 영향 결과의 "신경 쓸 사람"이 같은 함수를 써서 같은 기간을 같은 말로 보인다(감사 N3).
 */
export function windowLabel(window: string, lang: Lang = getLang()): string {
  const days = windowDays(window);
  return days ? tIn(lang, "code.impact.window_days", { days }) : tIn(lang, "code.impact.window_all");
}

/** "90d" → 90, 일 수가 아닌 기간("all")은 null. */
export function windowDays(window: string): number | null {
  const days = /^(\d+)d$/.exec(window)?.[1];
  return days ? Number(days) : null;
}

/** "최근 90일 3커밋" — 기간 안 커밋 수. 두 화면이 같은 문구. */
export function commitsIn(window: string, count: number, lang: Lang = getLang()): string {
  return tIn(lang, "code.impact.glance.people_commits", { window: windowLabel(window, lang), count });
}
