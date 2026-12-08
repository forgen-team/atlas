import { render } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { cursorLabel } from "../collect/SourceList";

describe("cursorLabel", () => {
  it("hides an internal JSON cursor behind plain words", () => {
    const { container } = render(<span>{cursorLabel('{"i":2,"u":{"repo":"x"}}')}</span>);
    expect(container.textContent).toBe(" · 다음 수집은 이어서 받음");
  });
  it("keeps a short cursor such as a timestamp", () => {
    const { container } = render(<span>{cursorLabel("2026-11-26T05:46:22Z")}</span>);
    expect(container.textContent).toContain("커서 2026-11-26T05:46:22Z");
  });
  it("shows nothing without a cursor", () => {
    expect(cursorLabel(null)).toBeNull();
  });
});
