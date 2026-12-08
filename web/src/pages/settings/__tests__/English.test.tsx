import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { stubApi, WS } from "@/src/pages/knowledge/__tests__/fixtures";
import { setLang } from "@/src/shared/i18n";
import { mockApi, renderApp } from "@/src/test/api";

const HANGUL = /[가-힣]/;

// The server names the AI tasks in Korean (egress.PointLabels) — the screen shows its own English names.
const POINTS = ["걸러내기", "정책 문장화", "결정 이유 요약", "컴포넌트·흐름 서술", "용어 대응 제안", "질의응답", "영향 설명", "질문 다듬기", "사용자 여정 설명"].map((label, i) => ({
  point: `L${i + 1}`, label, model: i === 5 || i === 6 ? "claude-opus-5-5" : "claude-sonnet-5-5", defaultModel: "claude-sonnet-5-5", enabled: true,
}));

const LLM = {
  provider: "claudecli", points: POINTS, maxCallsPerDay: 300, maxUsdPerDay: 5, deny: { paths: [], channels: [], projectKeys: [] },
  gatewayUrl: "", anthropicKey: { set: false }, gatewayToken: { set: false }, destination: "Anthropic (local claude CLI)",
  journeyAutoLimit: 20, journeyRetryLimit: 3, outputLanguage: "en", outputLanguageSetting: "en", outputLanguageSource: "stored",
  consent: null, consentValid: false, today: { calls: 1, costUsd: 0 },
};

const STATUS = {
  claudeCli: { installed: true, loggedIn: true, authMethod: "claude.ai", subscription: "max", version: "2.1" },
  providers: [{ name: "claudecli", label: "Claude CLI", destination: "Anthropic (local claude CLI)", note: "Consumer terms", available: true }],
};

const PREVIEW = {
  point: "L6", provider: "claudecli", model: "claude-opus-5-5", destination: "Anthropic", enabled: true, evidence: 1, refused: [],
  bytes: 300, estInputTokens: 1000, estOutputTokens: 500, estCostUsd: 0.01,
  sources: [{ kind: "code_span", count: 1, ratio: 1 }], samples: [], redactions: {}, consentValid: false,
  costlyPoints: [{ point: "L6", model: "claude-opus-5-5" }, { point: "L7", model: "claude-opus-5-5" }],
};

describe("settings in English (setLang en)", () => {
  it("hub: the rows read in English", async () => {
    setLang("en");
    stubApi({ "GET /v1/mode": { mode: "standalone" }, "GET /v1/workspaces": { workspaces: [] } });
    renderApp("/settings");
    const list = await screen.findByRole("list", { name: "Settings items" });
    expect(within(list).getByText("Collect")).toBeInTheDocument();
    expect(within(list).getByText("AI & outbound data")).toBeInTheDocument();
    expect(list.textContent).not.toMatch(HANGUL);
  });

  it("AI: tasks are named in people's words only (no L code, oss-r6 S8), and the form has no Korean left", async () => {
    setLang("en");
    stubApi({
      "GET /v1/mode": { mode: "standalone" },
      "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/llm/status": STATUS,
      "GET /v1/workspaces/ws1/settings/llm": LLM,
      "GET /v1/workspaces/ws1/egress": { rows: [] },
      "POST /v1/workspaces/ws1/egress/preview": PREVIEW,
    } as Record<string, object>);
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI settings" });
    const table = within(form).getByRole("table", { name: "Model per AI task" });
    expect(within(table).getByRole("rowheader", { name: "Question polishing" })).toHaveTextContent(/^Question polishing$/);
    expect(within(table).getByLabelText("Filtering model")).toHaveValue("claude-sonnet-5-5");
    expect(within(form).getByLabelText("Turn on User journey description")).toBeChecked();
    expect(within(form).getByText("1 call today · 0 = no limit")).toBeInTheDocument();
    expect(form.textContent).not.toMatch(HANGUL);
    expect(within(form).getByRole("radio", { name: "Korean" })).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "Preview" }));
    const preview = await screen.findByRole("region", { name: "Send preview" });
    expect(preview).toHaveTextContent("A sample send from the latest evidence has 1 piece of evidence, about 1,500 tokens, estimated $0.0100 [estimate]");
    expect(preview).toHaveTextContent("by source Code 100%");
    // R7 N17: every Opus task that is on is named (in words, no L code) with how to turn one off
    expect(within(preview).getByRole("note", { name: "Costly tasks" })).toHaveTextContent("Tasks that use the Opus model (they cost the most) and are on: Q&A · Impact explanation");
    expect(preview).toHaveTextContent("Turn one off with its switch above, or with the environment variable ATLAS_LLM_PROVIDER_<POINT>=none (for example ATLAS_LLM_PROVIDER_L6=none)");
    expect(screen.getByText("Nothing was sent in this period")).toBeInTheDocument();
  });

  it("AI on a phone (375): the task list is one block per task, not a table pushed off the right edge (r4 B3 qa)", async () => {
    setLang("en");
    const mm = window.matchMedia;
    window.matchMedia = ((q: string) => ({ matches: /max-width:\s*639px/.test(q), media: q, onchange: null, addEventListener: () => {}, removeEventListener: () => {}, addListener: () => {}, removeListener: () => {}, dispatchEvent: () => false })) as unknown as typeof window.matchMedia;
    try {
      stubApi({
        "GET /v1/mode": { mode: "standalone" },
        "GET /v1/workspaces": { workspaces: [WS] },
        "GET /v1/llm/status": STATUS,
        "GET /v1/workspaces/ws1/settings/llm": LLM,
        "GET /v1/workspaces/ws1/egress": { rows: [] },
        "POST /v1/workspaces/ws1/egress/preview": PREVIEW,
      } as Record<string, object>);
      renderApp("/settings/ai");
      const form = await screen.findByRole("form", { name: "AI settings" });
      expect(within(form).queryByRole("table", { name: "Model per AI task" })).toBeNull();
      const list = within(form).getByRole("list", { name: "Model per AI task" });
      expect(within(list).getByLabelText("Filtering model")).toHaveValue("claude-sonnet-5-5");
      expect(within(list).getByLabelText("Turn on User journey description")).toBeChecked();
    } finally {
      window.matchMedia = mm;
    }
  });

  it("AI: the server's Korean provider words (status, destination, consent) read in English, and nothing on the page is Korean", async () => {
    setLang("en");
    const dest = "Anthropic — 로컬 claude CLI(개인 Claude 구독) 경유";
    const off = "환경 변수(ATLAS_LLM_PROVIDER=none)로 꺼져 있어요";
    stubApi({
      "GET /v1/mode": { mode: "standalone" },
      "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/llm/status": {
        envProvider: "none",
        claudeCli: { installed: false, loggedIn: false, error: off },
        providers: [
          { name: "claudecli", label: "Claude CLI(개인 구독)", destination: dest, note: "개인 Claude 구독 계정으로 보냅니다.", available: false, reason: off },
          { name: "anthropic", label: "Anthropic API(API 키)", destination: "https://api.anthropic.com (Anthropic API)", note: "상업 약관을 따릅니다", available: false, reason: off },
          { name: "none", label: "끔(보내지 않음)", destination: "", note: "LLM 호출을 하지 않습니다.", available: true },
        ],
      },
      "GET /v1/workspaces/ws1/settings/llm": { ...LLM, envProvider: "none", destination: "", consent: { at: "2026-11-25T16:00:00Z", by: "me", provider: "claudecli", destination: dest } },
      "GET /v1/workspaces/ws1/egress": { rows: [] },
    } as Record<string, object>);
    renderApp("/settings/ai");
    const table = await screen.findByRole("table", { name: "What leaves this machine" });
    expect(within(table).getByRole("rowheader", { name: /Claude CLI \(personal subscription\)/ })).toHaveTextContent("Turned off by the environment variable (ATLAS_LLM_PROVIDER=none)");
    expect(table).toHaveTextContent("Anthropic — through the local claude CLI (personal Claude subscription)");
    expect(table).toHaveTextContent("Anthropic API (API key)");
    const form = await screen.findByRole("form", { name: "AI settings" });
    expect(document.querySelector("main")?.textContent).not.toMatch(HANGUL);
    // The form says once that the environment turned AI off (no second line under the picker).
    expect(form.textContent?.match(/Turned off by (an|the) environment variable/g) ?? []).toHaveLength(1);
  });

  it("Collect (S): workspace rows, status words and the empty states read in English", async () => {
    setLang("en");
    mockApi({
      "GET /v1/mode": { mode: "standalone" },
      "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/workspaces/ws1/sources": { sources: [{ id: "s1", workspaceId: "ws1", name: "api", path: "/repo/api", enabled: true, lastError: "no access" }] },
      "GET /v1/workspaces/ws1/jobs": { jobs: [] },
      "GET /v1/workspaces/ws1/publish/full": { connection: { configured: false, agent: false }, run: null, last: null },
    });
    renderApp("/settings/collect");
    const list = await screen.findByRole("list", { name: "Workspaces" });
    const row = within(list).getByRole("link");
    await waitFor(() => expect(row).toHaveTextContent("Repositories 1 · last collected: Not yet · 1 failed"));
    expect(screen.getByRole("link", { name: "New workspace" })).toHaveAttribute("href", "/settings/collect?new=1");
    expect(within(row).getByRole("img", { name: "Has problems" })).toBeInTheDocument();
  });
});
