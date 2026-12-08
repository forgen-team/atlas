import { fireEvent, render, screen, waitFor, within } from "@testing-library/react";
import { useState } from "react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Evidence } from "@/src/shared/api/knowledge";
import { EvidenceOpen } from "../EvidenceView";

const CODE = Array.from({ length: 12 }, (_, i) => `  line${i + 1}();`).join("\n");
const EV: Evidence = { id: "e1", kind: "code_span", state: "live", quote: CODE, locator: { repo: "auth", path: "src/a.ts", startLine: 1, endLine: 12, commit: "abcdef1" } };

function setWide(wide: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: wide && query.includes("min-width: 1024px"), media: query, onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  }));
}
afterEach(() => { vi.unstubAllGlobals(); });

/** 칩 하나 + 연 원문 — ClaimView·TurnView·JourneySteps 와 같은 짜임. */
function Chip() {
  const [open, setOpen] = useState(false);
  return (
    <div data-testid="claim">
      <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)}>E1</button>
      {open ? <EvidenceOpen item={{ evidence: EV }} index={0} onClose={() => setOpen(false)} /> : null}
    </div>
  );
}

describe("근거 원문 열기", () => {
  it("데스크톱(≥1024): 칩 아래 제자리 펼침, 다시 누르면 접힌다", () => {
    setWide(true);
    render(<Chip />);
    fireEvent.click(screen.getByRole("button", { name: "E1" }));
    expect(screen.queryByRole("dialog")).toBeNull();
    expect(within(screen.getByTestId("claim")).getByText(/line12\(\);/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "E1" }));
    expect(screen.queryByText(/line12\(\);/)).toBeNull();
  });

  it("폰: 하단 Sheet 로 열고, 닫기로 닫으면 칩도 접힌다", async () => {
    setWide(false);
    render(<Chip />);
    fireEvent.click(screen.getByRole("button", { name: "E1" }));
    const sheet = await screen.findByRole("dialog", { name: "근거 E1" });
    expect(within(sheet).getByText(/line12\(\);/)).toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole("button", { name: "닫기" }));
    await waitFor(() => expect(screen.queryByRole("dialog")).toBeNull());
    expect(screen.getByRole("button", { name: "E1", hidden: true })).toHaveAttribute("aria-expanded", "false");
  });
});
