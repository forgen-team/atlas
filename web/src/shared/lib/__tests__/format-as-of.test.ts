import { describe, expect, it } from "vitest";
import { formatAsOf } from "../format";

describe("formatAsOf (셸 today-cards 와 같은 규칙)", () => {
  const now = new Date(2026, 10, 27, 15, 0, 0);
  it("1분 안이면 지금", () => {
    expect(formatAsOf(new Date(2026, 10, 27, 14, 59, 30).toISOString(), now)).toBe("지금");
  });
  it("오늘이면 시각만", () => {
    expect(formatAsOf(new Date(2026, 10, 27, 12, 43).toISOString(), now)).toBe("오후 12:43");
  });
  it("어제면 어제 + 시각", () => {
    expect(formatAsOf(new Date(2026, 10, 26, 23, 10).toISOString(), now)).toBe("어제 오후 11:10");
  });
  it("그 전이면 날짜만", () => {
    expect(formatAsOf(new Date(2026, 10, 25, 9, 0).toISOString(), now)).toBe("11월 25일");
  });
  it("못 읽으면 빈 글자", () => {
    expect(formatAsOf("x", now)).toBe("");
    expect(formatAsOf(null, now)).toBe("");
  });
});
