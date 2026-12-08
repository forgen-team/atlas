import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { BreakablePath } from "../impact/NodeList";

/** 점검 A4: 폰에서 "routes/in / dex.ts" 처럼 낱말 중간에서 끊기지 않게 `/` 뒤에만 줄바꿈 자리. */
describe("BreakablePath", () => {
  it("puts a <wbr> after every slash and keeps the text", () => {
    const { container } = render(<span><BreakablePath path="src/customers/services/index.ts" /></span>);
    expect(container.textContent).toBe("src/customers/services/index.ts");
    expect(container.querySelectorAll("wbr")).toHaveLength(3);
    expect(container.innerHTML).toContain("services/<wbr>index.ts");
  });
});
