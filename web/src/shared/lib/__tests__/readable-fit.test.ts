import { describe, expect, it } from "vitest";
import { READABLE_FIT, READABLE_ZOOM, readableViewport } from "../readable-fit";

describe("readableViewport", () => {
  it("fits a small graph and centres it", () => {
    const v = readableViewport({ x: 0, y: 0, width: 400, height: 200 }, { width: 1000, height: 600 }, READABLE_FIT);
    expect(v.zoom).toBe(1.1);
    expect(v.x).toBeCloseTo((1000 - 440) / 2);
    expect(v.y).toBeCloseTo((600 - 220) / 2);
  });

  it("never shrinks below the readable zoom and shows a too-big graph from its top-left", () => {
    const v = readableViewport({ x: 100, y: 50, width: 4000, height: 3000 }, { width: 600, height: 400 }, READABLE_FIT);
    expect(v.zoom).toBe(READABLE_ZOOM);
    expect(v.x).toBeCloseTo(16 - 100 * READABLE_ZOOM);
    expect(v.y).toBeCloseTo(16 - 50 * READABLE_ZOOM);
  });

  it("keeps a right strip free for the zoom buttons (QA-30)", () => {
    // 4열 영향 그래프(920px)를 wide 본문 캔버스(894px)에: 컨트롤 자리 44px 를 빼도 읽히는 배율로 다 들어간다
    const o = { ...READABLE_FIT, align: "top" as const, reserveRight: 44 };
    const v = readableViewport({ x: 0, y: 0, width: 920, height: 2000 }, { width: 894, height: 600 }, o);
    expect(v.zoom).toBeGreaterThanOrEqual(READABLE_ZOOM);
    expect(v.x + 920 * v.zoom).toBeLessThanOrEqual(894 - 16 - 44 + 0.001);
  });

  it("pins to the top when asked, even if there is room below", () => {
    const v = readableViewport({ x: 0, y: 0, width: 400, height: 100 }, { width: 1000, height: 800 }, { ...READABLE_FIT, align: "top" });
    expect(v.y).toBe(16);
  });
});
