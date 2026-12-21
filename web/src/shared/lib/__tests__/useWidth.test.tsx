import { describe, expect, it, vi } from "vitest";
import { render } from "@testing-library/react";
import { fitCols, useWidth } from "../useWidth";

describe("fitCols: 칸 하나가 최소 폭 이상 되는 칸 수", () => {
  it("폭·최소 폭·칸 사이로 고르고 1~max 로 자른다", () => {
    expect(fitCols(0, 300, 24, 2)).toBe(1);
    expect(fitCols(623, 300, 24, 2)).toBe(1);
    expect(fitCols(624, 300, 24, 2)).toBe(2);
    expect(fitCols(5000, 300, 24, 2)).toBe(2);
    expect(fitCols(1244, 400, 12, 3)).toBe(3);
  });
});

describe("useWidth: 요소의 실제 폭", () => {
  it("창 폭이 아니라 붙인 요소의 폭을 돌려준다", () => {
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 390, height: 0, x: 0, y: 0, top: 0, left: 0, right: 390, bottom: 0, toJSON: () => ({}) } as DOMRect);
    function Probe() {
      const [ref, width] = useWidth();
      return <div ref={ref} data-width={width} />;
    }
    const { container } = render(<Probe />);
    expect(container.firstElementChild).toHaveAttribute("data-width", "390");
    vi.restoreAllMocks();
  });
});
