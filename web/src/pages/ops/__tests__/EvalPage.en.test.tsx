import { screen, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { setLang } from "@/src/shared/i18n";
import { renderApp } from "@/src/test/api";
import { stubApi, WS } from "@/src/pages/knowledge/__tests__/fixtures";
import type { EvalItem } from "../eval/api";

afterEach(() => vi.unstubAllGlobals());

const ITEM: EvalItem = { id: "i1", type: "trap", question: "How often is the release meeting?", expected: "", refs: ["docs/release.md"], answerable: false, change: [], breaks: [], note: "" };

describe("eval screen in English", () => {
  beforeEach(() => { setLang("en"); });

  it("shows the item list, runs, verdict queue and automatic check in English", async () => {
    stubApi({
      "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/workspaces/ws1/sources": { sources: [] },
      "GET /v1/workspaces/ws1/review-queue/counts": { counts: { recheck: 0, conflicts: 0, questions: 0, unreviewed: 0 }, badge: 0 },
      "GET /v1/workspaces/ws1/settings/llm": { provider: "none", points: [] },
      "GET /v1/workspaces/ws1/eval/runs": { runs: [] },
      "GET /v1/workspaces/ws1/eval/items": { items: [ITEM], distribution: [{ type: "trap", label: "함정", target: 4, count: 1 }] },
    });
    renderApp("/ops/eval");
    expect(await screen.findByRole("heading", { level: 1, name: "Evaluation" })).toBeInTheDocument();
    const list = await screen.findByRole("list", { name: "Item list" });
    expect(within(list).getByText("Trap · Not in the data · 1 evidence location")).toBeInTheDocument();
    // 서버 이름표는 한국어로 오지만 칩은 화면 언어로 보인다
    const chips = screen.getByRole("list", { name: "Distribution by type" });
    expect(within(chips).getByText("Trap")).toBeInTheDocument();
    expect(within(chips).queryByText(/함정/)).not.toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Golden set items" })).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "All 1" })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Runs" })).toBeInTheDocument();
    expect(screen.getByText(/AI is off — turn it on in Settings > AI\./)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: /Run pilot \(1 item\)/ })).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "Automatic check" })).toBeInTheDocument();
  });
});
