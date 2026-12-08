import { afterEach, describe, expect, it } from "vitest";
import { setLang } from "@/src/shared/i18n";
import { formatTime } from "../format";

/** 영향 결과 등의 시각: 달 이름·네 자리 연도라 "12/4/26" 처럼 월/일/연이 헷갈리지 않는다(감사 S7). */
describe("formatTime", () => {
  afterEach(() => setLang("ko"));
  it("en: month name, day, four-digit year, clock", () => {
    setLang("en");
    expect(formatTime("2026-12-04T04:56:00Z")).toMatch(/^Dec 4, 2026, \d{1,2}:56\s?[AP]M$/);
  });
  it("ko: 연·월·일을 글자로", () => {
    setLang("ko");
    expect(formatTime("2026-12-04T04:56:00Z")).toMatch(/^2026년 12월 4일 (오전|오후) \d{1,2}:56$/);
  });
  it("empty and unreadable values", () => {
    expect(formatTime(null)).toBe("");
    expect(formatTime("not a date")).toBe("not a date");
  });
});
