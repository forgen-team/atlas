import { describe, expect, it } from "vitest";
import { formatDateTime } from "../format";

/** 정책 24 kstDateTime: 한국 시간 "11월 27일 19:07", 초 없음, 올해가 아니면 연도(점검 A7). */
describe("formatDateTime", () => {
  const now = new Date("2026-11-30T03:00:00Z");
  it("this year: month · day · 24h clock in KST, no seconds", () => {
    expect(formatDateTime("2026-11-27T10:07:21Z", now)).toBe("11월 27일 19:07");
  });
  it("another year adds the year", () => {
    expect(formatDateTime("2025-01-02T15:00:00Z", now)).toBe("2025년 1월 3일 00:00");
  });
  it("empty and unreadable values", () => {
    expect(formatDateTime(null, now)).toBe("");
    expect(formatDateTime("not a date", now)).toBe("not a date");
  });
});
