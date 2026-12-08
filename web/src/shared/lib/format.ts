import { getLang, t } from "@/src/shared/i18n";

/** 화면 언어의 날짜 로캘(브라우저 로캘이 아니라 화면 언어를 따른다). */
const locale = () => (getLang() === "en" ? "en-US" : "ko-KR");
/** 화면 언어의 짧은 달 이름(11 → "Nov" · "11월"). */
const monthName = (month: number) => new Date(Date.UTC(2000, month - 1, 1)).toLocaleString(locale(), { month: "short", timeZone: "UTC" });

/**
 * ISO 시각 → "2026년 12월 4일 오후 1:56" · "Dec 4, 2026, 1:56 PM" — 달은 이름으로, 연도는 네 자리로
 * 써서 월/일/연 순서를 헷갈리지 않게(감사 S7: "12/4/26"). 값이 없거나 읽을 수 없으면 빈 값/그대로.
 */
export function formatTime(iso: string | null | undefined): string {
  if (!iso) { return ""; }
  const date = new Date(iso);
  if (Number.isNaN(date.getTime())) { return iso; }
  return date.toLocaleString(locale(), { year: "numeric", month: "short", day: "numeric", hour: "numeric", minute: "2-digit" });
}

const clock = (d: Date) => d.toLocaleTimeString(locale(), { hour: "numeric", minute: "2-digit" });
const dayKey = (d: Date) => `${d.getFullYear()}-${d.getMonth()}-${d.getDate()}`;

/**
 * 오늘 묶음 머리의 기준 시각(Witems 셸 today-cards formatAsOf 와 같은 규칙):
 * 1분 안 "지금", 오늘 "오후 12:43", 어제 "어제 오후 11:10", 그 전 "11월 25일". 못 읽으면 빈 글자.
 */
export function formatAsOf(iso: string | null | undefined, now: Date = new Date()): string {
  if (!iso) { return ""; }
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) { return ""; }
  if (Math.abs(now.getTime() - d.getTime()) < 60_000) { return t("common.time.now"); }
  if (dayKey(d) === dayKey(now)) { return clock(d); }
  const yesterday = new Date(now);
  yesterday.setDate(now.getDate() - 1);
  if (dayKey(d) === dayKey(yesterday)) { return t("common.time.yesterday", { time: clock(d) }); }
  return t("common.date.month_day", { month: monthName(d.getMonth() + 1), day: d.getDate() });
}

const KST = "Asia/Seoul";

/** 한국 시간 부분(연·월·일·시·분). */
function kstParts(d: Date): Record<"year" | "month" | "day" | "hour" | "minute", number> {
  const parts = new Intl.DateTimeFormat("en-US", { timeZone: KST, year: "numeric", month: "numeric", day: "numeric", hour: "numeric", minute: "numeric", hourCycle: "h23" }).formatToParts(d);
  const get = (type: Intl.DateTimeFormatPartTypes) => Number(parts.find((p) => p.type === type)?.value ?? 0);
  return { year: get("year"), month: get("month"), day: get("day"), hour: get("hour"), minute: get("minute") };
}

/**
 * 서버 시각 → 한국 시간 "11월 27일 19:07"(정책 24 kstDateTime — 초 없음, 올해가 아니면 "2025년 11월 27일 19:07").
 * 브라우저 로캘·시간대에 따라 바뀌지 않는다(점검 A7). 못 읽으면 원문.
 */
export function formatDateTime(iso: string | null | undefined, now: Date = new Date()): string {
  if (!iso) { return ""; }
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) { return iso; }
  const p = kstParts(d);
  const pad = (n: number) => String(n).padStart(2, "0");
  const date = { month: monthName(p.month), day: p.day, time: `${pad(p.hour)}:${pad(p.minute)}` };
  return p.year === kstParts(now).year ? t("common.date.month_day_time", date) : t("common.date.year_month_day_time", { ...date, year: p.year });
}
