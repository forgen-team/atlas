import { PAGE_WIDTH_MAX, SHELL_FRAME_MAX } from "@forgen-team/ui";
import { describe, expect, it } from "vitest";
import { screenKindOf, screenWidthFor } from "../screen-width";

/** atlas 화면 폭 규칙(QA-27·28, 셸 점검 2026-12-02 #4·#5, 시안 v2): 종류는 앱이, 폭은 키트가. split 앱 자리 전체(정책 20 §7 C-8 개정 4) · read 768(그림 전체 폭 canvas 는 지도와 함께 없어졌다). 결정 17: 답은 기능과 한 화면이라 /answers 가 split. */
describe("screen width rule", () => {
  it.each([
    ["/", "split"],
    ["/answers", "split"],
    ["/answers/t1", "split"],
    ["/answersx", "split"],
    // 옛 주소는 /answers·/ 로 넘기는 자리 — 넘기기 전 한 번 그려져도 기능 화면과 같은 폭(결정 17)
    ["/ask", "split"],
    ["/ask/t1", "split"],
    ["/features/orders", "split"],
    ["/featuresx", "split"],
    ["/map", "split"],
    ["/map/area/a1", "split"],
    ["/knowledge", "split"],
    ["/ops/eval", "split"],
    ["/settings", "read"],
    ["/settings/ai", "read"],
    ["/settings/collect/ws1", "read"],
    ["/settingsx", "split"],
    // 없는 주소(404)도 split — 머리줄 '설정' 버튼이 기능 화면과 같은 오른쪽 끝에 온다(감사 S9)
    ["/mapx", "split"],
    ["/nowhere", "split"],
  ])("%s → %s", (path, kind) => {
    expect(screenKindOf(path)).toBe(kind);
  });

  it("기능 목록 `/` 은 split(앱 자리 전체), 첫 사용 중 선언(default)만 따라 read", () => {
    expect(screenWidthFor("/", null)).toBe("split");
    expect(screenWidthFor("/", "split")).toBe("split");
    expect(screenWidthFor("/", "default")).toBe("default");
  });

  it("다른 화면은 선언과 상관없이 종류의 폭 — 필터·탭이 선언을 바꿔도 폭이 같다", () => {
    for (const declared of [null, "narrow", "default", "wide", "split", "full", "reading"] as const) {
      expect(screenWidthFor("/features/orders", declared)).toBe("split");
      expect(screenWidthFor("/settings/ai", declared)).toBe("default");
      expect(screenWidthFor("/answers/t1", declared)).toBe("split");
    }
  });

  // 한 틀 = 앱 자리 전체: 목록형은 상한 없이 채우고, 설정은 768 로 왼쪽에 붙는다. 셸 틀도 상한이 없다.
  it("split 화면은 상한이 없고(앱 자리 전체) read 화면만 768 — 셸 한 틀도 상한 없음", () => {
    for (const path of ["/", "/features/orders", "/answers/t1", "/knowledge", "/ops/eval"]) {
      expect(PAGE_WIDTH_MAX[screenWidthFor(path, null)]).toBeUndefined();
    }
    expect(PAGE_WIDTH_MAX[screenWidthFor("/settings/ai", null)]).toBe("768px");
    expect(SHELL_FRAME_MAX).toBe("none");
  });
});
