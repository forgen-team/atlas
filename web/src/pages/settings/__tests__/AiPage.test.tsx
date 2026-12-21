import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, onTestFinished, vi } from "vitest";
import { stubApi, WS, type ApiCall } from "@/src/pages/knowledge/__tests__/fixtures";
import { READ_ONLY_REASON } from "@/src/shared/lib/read-only";
import { renderApp } from "@/src/test/api";
const W_MODE = { mode: "witems", readOnly: true };

const POINTS = ["걸러내기", "정책 문장화", "결정 이유 요약", "컴포넌트·흐름 서술", "용어 대응 제안", "질의응답", "영향 설명", "질문 다듬기", "사용자 여정 설명"].map((label, i) => ({
  point: `L${i + 1}`, label, model: i === 5 || i === 6 ? "claude-opus-5-5" : "claude-haiku-5-5", defaultModel: "claude-haiku-5-5", enabled: true,
}));

function llmSettings(over: Record<string, unknown> = {}) {
  return {
    provider: "claudecli", points: POINTS, maxCallsPerDay: 300, maxUsdPerDay: 5, deny: { paths: [], channels: [], projectKeys: [] },
    gatewayUrl: "", anthropicKey: { set: false }, gatewayToken: { set: false }, destination: "Anthropic — 로컬 claude CLI(개인 Claude 구독) 경유",
    journeyAutoLimit: 20, journeyRetryLimit: 3,
    outputLanguage: "en", outputLanguageSetting: "en", outputLanguageSource: "stored",
    consent: null, consentValid: false, today: { calls: 0, costUsd: 0 }, ...over,
  };
}

const STATUS = {
  claudeCli: { installed: true, loggedIn: true, authMethod: "claude.ai", subscription: "max", version: "2.1" },
  providers: [
    { name: "claudecli", label: "Claude CLI(개인 구독)", destination: "Anthropic — 로컬 claude CLI(개인 Claude 구독) 경유", termsUrl: "https://www.anthropic.com/legal/consumer-terms", note: "소비자 약관을 따릅니다", available: true },
    { name: "anthropic", label: "Anthropic API(API 키)", destination: "https://api.anthropic.com (Anthropic API)", note: "상업 약관", available: false, reason: "API 키가 필요해요" },
    { name: "none", label: "끔", destination: "", note: "", available: true },
  ],
};

const PREVIEW = {
  point: "L6", provider: "claudecli", model: "claude-opus-5-5", destination: "Anthropic — 로컬 claude CLI", enabled: true, evidence: 12, refused: [{ evidenceId: "e9", reason: "보내지 않음 목록" }],
  bytes: 3000, estInputTokens: 1600, estOutputTokens: 1500, estCostUsd: 0.0364,
  sources: [{ kind: "code_span", count: 9, ratio: 0.75 }, { kind: "issue_comment", count: 3, ratio: 0.25 }],
  samples: [{ evidenceId: "e2", kind: "issue_comment", label: "SHOP-1", text: 'E2 [issue_comment SHOP-1] "고객 주민번호 «PII:rrn» 확인"', masked: 1 }],
  redactions: { rrn: 1 }, consentValid: false,
};

const ROW = {
  id: 1, at: "2026-11-25T16:09:36.272Z", point: "L8", provider: "claudecli", model: "claude-haiku-5-5", destination: "Anthropic",
  evidenceIds: ["e1", "e2"], bytes: 22, redactions: { total: 1 }, payloadSha256: "368931ee1dfb51e5f5213c3d6788a14b", ok: true, inputTokens: 634, outputTokens: 4, costUsd: 0.0001,
};

function routes(state: { settings: ReturnType<typeof llmSettings> }, extra: Record<string, unknown> = {}) {
  return {
    "GET /v1/mode": { mode: "standalone" },
    "GET /v1/workspaces": { workspaces: [WS] },
    "GET /v1/llm/status": STATUS,
    "GET /v1/workspaces/ws1/settings/llm": () => ({ body: state.settings }),
    "GET /v1/workspaces/ws1/egress": { rows: [] },
    "GET /v1/workspaces/ws1/export/settings": { punisherUrl: "", includeDecision: false, atlasUrl: "" },
    ...extra,
  } as Record<string, object>;
}

describe("settings › AI·외부 전송", () => {
  it("saves provider, point switches, caps and the do-not-send list", async () => {
    const state = { settings: llmSettings() };
    const calls = stubApi(routes(state, {
      "PUT /v1/workspaces/ws1/settings/llm": (call: ApiCall) => {
        const body = call.body as { provider: string };
        state.settings = llmSettings({ provider: body.provider, anthropicKey: { set: true, hint: "…9876", source: "stored" } });
        return { body: state.settings };
      },
    }));
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    expect(await within(form).findByText(/claude CLI 로그인됨/)).toBeInTheDocument();
    fireEvent.click(within(form).getByLabelText("Anthropic API"));
    fireEvent.change(within(form).getByLabelText("Anthropic API 키"), { target: { value: "fake-key-9876" } });
    fireEvent.click(within(form).getByLabelText("걸러내기 켜기"));
    fireEvent.change(within(form).getByLabelText("하루 호출 상한"), { target: { value: "50" } });
    fireEvent.change(within(form).getByLabelText("경로"), { target: { value: "hr/\napps/payroll" } });
    fireEvent.click(within(form).getByRole("button", { name: "AI 설정 저장" }));
    expect(await screen.findByText("AI 설정을 저장했어요")).toBeInTheDocument();
    const put = calls.find((c) => c.method === "PUT")!.body as Record<string, unknown> & { points: Array<{ point: string; enabled: boolean }>; deny: { paths: string[] } };
    expect(put).toMatchObject({ provider: "anthropic", anthropicApiKey: "fake-key-9876", maxCallsPerDay: 50 });
    expect(put.points.find((p) => p.point === "L1")?.enabled).toBe(false);
    expect(put.deny.paths).toEqual(["hr/", "apps/payroll"]);
    expect(await screen.findByText(/저장됨 …9876/)).toBeInTheDocument();
    expect(screen.getByLabelText("Anthropic API 키")).toHaveValue("");
  }, 15_000); // 입력·저장 단계가 많아 전체 병렬 실행 부하에서 기본 5초를 넘긴다

  it("ATLAS_LLM_PROVIDER=none: the saved provider stays chosen, one line says the variable turned AI off, no consent controls", async () => {
    const state = { settings: llmSettings({ envProvider: "none", destination: "", consent: { at: "2026-11-25T16:00:00Z", by: "me", provider: "claudecli", destination: "Anthropic" } }) };
    stubApi(routes(state));
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    expect(within(form).getByLabelText("Claude CLI(개인 구독)")).toBeChecked();
    expect(within(form).getByText("환경 변수로 꺼져 있어요 — 저장은 되지만 ATLAS_LLM_PROVIDER 를 지워야 적용돼요")).toBeInTheDocument();
    expect(await screen.findByText((_, el) => el?.tagName === "P" && el.textContent === "환경 변수로 꺼져 있어 아무것도 보내지 않아요.")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "미리보기" })).not.toBeInTheDocument();
  });

  it("the preview names every Opus task that is on and how to turn one off (R7 N17)", async () => {
    const state = { settings: llmSettings() };
    stubApi(routes(state, {
      "POST /v1/workspaces/ws1/egress/preview": { ...PREVIEW, costlyPoints: [{ point: "L6", model: "claude-opus-5-5" }, { point: "L7", model: "claude-opus-5-5" }] },
    }));
    renderApp("/settings/ai");
    await screen.findByRole("table", { name: "외부로 나가는 것" });
    fireEvent.click(screen.getByRole("button", { name: "미리보기" }));
    const preview = await screen.findByRole("region", { name: "전송 미리보기" });
    const note = within(preview).getByRole("note", { name: "비용이 큰 작업" });
    expect(note).toHaveTextContent("Opus 모델을 쓰는(비용이 가장 큰) 켜진 작업: 질의응답 · 영향 설명");
    expect(note).toHaveTextContent("ATLAS_LLM_PROVIDER_<POINT>=none");
    expect(note).toHaveTextContent("ATLAS_LLM_PROVIDER_L6=none");
  });

  it("the preview shows no cost note when no Opus task is on", async () => {
    const state = { settings: llmSettings() };
    stubApi(routes(state, { "POST /v1/workspaces/ws1/egress/preview": { ...PREVIEW, costlyPoints: [] } }));
    renderApp("/settings/ai");
    await screen.findByRole("table", { name: "외부로 나가는 것" });
    fireEvent.click(screen.getByRole("button", { name: "미리보기" }));
    const preview = await screen.findByRole("region", { name: "전송 미리보기" });
    expect(within(preview).queryByRole("note")).toBeNull();
  });

  it("shows the preview with masked samples, then records consent", async () => {
    const state = { settings: llmSettings() };
    const calls = stubApi(routes(state, {
      "POST /v1/workspaces/ws1/egress/preview": PREVIEW,
      "POST /v1/workspaces/ws1/egress/consent": () => {
        const consent = { at: "2026-11-26T00:00:00Z", by: "local-user", provider: "claudecli", destination: "Anthropic — 로컬 claude CLI" };
        state.settings = llmSettings({ consent, consentValid: true });
        return { status: 201, body: consent };
      },
    }));
    renderApp("/settings/ai");
    const table = await screen.findByRole("table", { name: "외부로 나가는 것" });
    expect(within(table).getByRole("link", { name: /공급자 약관 확인/ })).toHaveAttribute("href", "https://www.anthropic.com/legal/consumer-terms");
    expect(await screen.findByText(/아직 동의하지 않았어요/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "이 내용으로 외부 전송에 동의" })).toBeNull();

    fireEvent.click(screen.getByRole("button", { name: "미리보기" }));
    const preview = await screen.findByRole("region", { name: "전송 미리보기" });
    expect(within(preview).getByText("12개")).toBeInTheDocument();
    expect(within(preview).getByText(/소스별 코드 75% · 이슈 코멘트 25%/)).toBeInTheDocument();
    expect(within(preview).getByText(/«PII:rrn»/)).toBeInTheDocument();
    // 보여 주는 표본이 전체 중 몇 개인지(감사 S17)
    expect(within(preview).getByRole("heading", { name: "마스킹 후 표본 12개 중 1개" })).toBeInTheDocument();
    expect(calls.find((c) => c.url.pathname.endsWith("/egress/preview"))?.body).toEqual({ point: "L6" });

    fireEvent.click(screen.getByRole("button", { name: "이 내용으로 외부 전송에 동의" }));
    expect(await screen.findByText(/동의함 —/)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "동의 철회" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "전송 미리보기" })).toBeNull();
  });

  it("lists the outbound log by day and links the CSV export", async () => {
    const state = { settings: llmSettings() };
    const calls = stubApi(routes(state, { "GET /v1/workspaces/ws1/egress": { rows: [ROW] } }));
    renderApp("/settings/ai");
    const table = await screen.findByRole("table", { name: "전송 기록" });
    const cells = within(table).getAllByRole("row")[1]!;
    expect(within(cells).getByText("질문 다듬기")).toBeInTheDocument();
    expect(within(cells).getByText("성공")).toBeInTheDocument();
    expect(within(cells).getByText("368931ee1dfb")).toBeInTheDocument();
    const q = calls.find((c) => c.url.pathname.endsWith("/egress"))!.url.searchParams;
    expect(q.get("from")).toMatch(/^\d{4}-\d{2}-\d{2}$/);
    expect(screen.getByRole("link", { name: "CSV 내보내기" }).getAttribute("href")).toContain("format=csv");

    fireEvent.change(screen.getByLabelText("시작"), { target: { value: "2026-11-01" } });
    await waitFor(() => expect(calls.some((c) => c.url.searchParams.get("from") === "2026-11-01")).toBe(true));
  });

  it("on the server copy (W): the Witems AI account row, preview open, no consent buttons", async () => {
    const state = { settings: llmSettings() };
    stubApi(routes(state, { "GET /v1/mode": W_MODE, "POST /v1/workspaces/ws1/egress/preview": PREVIEW }));
    renderApp("/settings/ai");
    const row = await screen.findByRole("link", { name: /Witems 설정 › AI·키/ });
    expect(row).toHaveAttribute("href", expect.stringMatching(/\/settings$/));
    expect(screen.queryByRole("form", { name: "AI 설정" })).toBeNull();
    const field = await screen.findByLabelText("수집 뒤 여정 설명 자동 생성");
    expect(field).toHaveValue(20);
    expect(field).toHaveAttribute("readonly");
    expect(field).not.toBeDisabled();
    const notes = await screen.findAllByRole("note");
    expect(notes.length).toBeGreaterThan(0);
    for (const n of notes) { expect(n).toHaveTextContent("맥에서 바꾸면 다음 사본에 반영돼요"); }
    fireEvent.click(screen.getByRole("button", { name: "미리보기" }));
    expect(await screen.findByRole("region", { name: "전송 미리보기" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "이 내용으로 외부 전송에 동의" })).toBeNull();
    expect(screen.queryByRole("button", { name: "동의 철회" })).toBeNull();
  });

  it("L9 사용자 여정 설명: own row, and the per-collection count saves with the form (off when L9 is off)", async () => {
    const state = { settings: llmSettings() };
    const calls = stubApi(routes(state, {
      "PUT /v1/workspaces/ws1/settings/llm": (call: ApiCall) => ({ body: { ...state.settings, ...(call.body as object) } }),
    }));
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    expect(within(form).getByRole("rowheader", { name: "사용자 여정 설명" })).toBeInTheDocument();
    const count = within(form).getByLabelText("수집 뒤 여정 설명 자동 생성");
    const retry = within(form).getByLabelText("실패하면 건너뛰기");
    expect(count).toHaveValue(20);
    expect(retry).toHaveValue(3);
    expect(count).not.toBeDisabled();
    fireEvent.click(within(form).getByLabelText("사용자 여정 설명 켜기"));
    expect(count).toBeDisabled();
    expect(retry).toBeDisabled();
    fireEvent.click(within(form).getByLabelText("사용자 여정 설명 켜기"));
    expect(count).not.toBeDisabled();
    expect(retry).not.toBeDisabled();

    fireEvent.change(count, { target: { value: "5" } });
    fireEvent.change(retry, { target: { value: "2" } });
    fireEvent.click(within(form).getByRole("button", { name: "AI 설정 저장" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PUT")).toBe(true));
    expect(calls.find((c) => c.method === "PUT")!.body).toMatchObject({ journeyAutoLimit: 5, journeyRetryLimit: 2 });
  });

  it("W: the count and the retry limit are read-only and dimmed when the Mac turned L9 off", async () => {
    const points = POINTS.map((p) => (p.point === "L9" ? { ...p, enabled: false } : p));
    stubApi(routes({ settings: llmSettings({ points, journeyAutoLimit: 7, journeyRetryLimit: 4 }) }, { "GET /v1/mode": W_MODE }));
    renderApp("/settings/ai");
    const field = await screen.findByLabelText("수집 뒤 여정 설명 자동 생성");
    expect(field).toHaveValue(7);
    expect(field).toBeDisabled();
    const retry = screen.getByLabelText("실패하면 건너뛰기");
    expect(retry).toHaveValue(4);
    expect(retry).toHaveAttribute("readonly");
    expect(within(screen.getByRole("region", { name: "사용자 여정 설명" })).getByRole("note")).toHaveTextContent(READ_ONLY_REASON.settings);
  });

  it("AI 출력 언어: S picks English or 한국어 and saves it with the form; ATLAS_OUTPUT_LANG is one line", async () => {
    const state = { settings: llmSettings({ outputLanguage: "ko", outputLanguageSetting: "en", outputLanguageSource: "env", envOutputLanguage: "ko" }) };
    const calls = stubApi(routes(state, {
      "PUT /v1/workspaces/ws1/settings/llm": (call: ApiCall) => ({ body: { ...state.settings, ...(call.body as object) } }),
    }));
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    const group = within(form).getByRole("radiogroup", { name: "AI 출력 언어" });
    expect(within(group).getByRole("radio", { name: "English" })).toBeChecked();
    expect(within(form).getByText(/ATLAS_OUTPUT_LANG=ko/)).toBeInTheDocument();
    fireEvent.click(within(group).getByRole("radio", { name: "한국어" }));
    fireEvent.click(within(form).getByRole("button", { name: "AI 설정 저장" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PUT")).toBe(true));
    expect(calls.find((c) => c.method === "PUT")!.body).toMatchObject({ outputLanguage: "ko" });
  });

  it("W: the output language is read-only with the reason", async () => {
    stubApi(routes({ settings: llmSettings({ outputLanguage: "ko", outputLanguageSetting: "ko" }) }, { "GET /v1/mode": W_MODE }));
    renderApp("/settings/ai");
    const field = await screen.findByLabelText("출력 언어");
    expect(field).toHaveValue("한국어");
    expect(field).toHaveAttribute("readonly");
    expect(within(screen.getByRole("region", { name: "AI 출력 언어" })).getByRole("note")).toHaveTextContent(READ_ONLY_REASON.settings);
    expect(screen.queryByRole("radiogroup", { name: "AI 출력 언어" })).toBeNull();
  });
});

describe("settings › AI — 고른 공급자에 맞는 표시(oss-r6 S5·S8)", () => {
  const missing = { ...STATUS, claudeCli: { installed: false, loggedIn: false, errorCode: "not_found" } };

  it("claude CLI 경고는 claude CLI 를 고른 때만 — Anthropic API·끔으로 바꾸면 사라진다", async () => {
    stubApi(routes({ settings: llmSettings() }, { "GET /v1/llm/status": missing }));
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    expect(await within(form).findByText("claude CLI 를 찾지 못했어요")).toBeInTheDocument();
    fireEvent.click(within(form).getByLabelText("Anthropic API"));
    expect(within(form).queryByText("claude CLI 를 찾지 못했어요")).toBeNull();
    fireEvent.click(within(form).getByLabelText("끔(보내지 않음)"));
    expect(within(form).queryByText("claude CLI 를 찾지 못했어요")).toBeNull();
  });

  it("변경 영향의 '설정에서 바꾸기'(#ai-points)로 오면 AI 작업 표까지 내린다", async () => {
    const state = { settings: llmSettings({ provider: "claudecli" }) };
    stubApi(routes(state));
    const scrolled: string[] = [];
    const was = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = vi.fn(function (this: Element) { scrolled.push(this.id); });
    onTestFinished(() => { Element.prototype.scrollIntoView = was; });
    renderApp("/settings/ai#ai-points");
    await waitFor(() => expect(scrolled).toContain("ai-points"));
    expect(document.getElementById("ai-points")).toContainElement(screen.getByRole("table", { name: "지점별 모델" }));
  });

  it("AI 작업 목록에 코드(L1~L9)를 보이지 않고, 공급자가 꺼져 있으면 켬 칸을 비우고 막는다 — 저장값은 그대로 보낸다", async () => {
    const state = { settings: llmSettings({ provider: "none" }) };
    const calls = stubApi(routes(state, { "PUT /v1/workspaces/ws1/settings/llm": () => ({ body: state.settings }) }));
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    const table = await within(form).findByRole("table", { name: "지점별 모델" });
    expect(within(table).queryByText(/^L\d+$/)).toBeNull();
    const box = within(table).getByLabelText("걸러내기 켜기");
    expect(box).not.toBeChecked();
    expect(box).toBeDisabled();
    fireEvent.click(within(form).getByLabelText("Claude CLI(개인 구독)"));
    expect(within(table).getByLabelText("걸러내기 켜기")).toBeChecked();
    expect(within(table).getByLabelText("걸러내기 켜기")).toBeEnabled();
    fireEvent.click(within(form).getByRole("button", { name: "AI 설정 저장" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PUT")).toBe(true));
    const put = calls.find((c) => c.method === "PUT")!.body as { points: Array<{ point: string; enabled: boolean }> };
    // 비싼 모델(Opus)이 붙은 지점은 처음 켤 때 꺼진 채로 시작(감사 r7 N17) — 영향 설명 L7 은 변경 영향 묻기의 답이라 켠 채로(2026-12-09)
    expect(put.points.filter((p) => !p.enabled).map((p) => p.point)).toEqual(["L6"]);
  });

  it("공급자를 처음 켜면 Opus 지점(영향 설명 L7 빼고)은 꺼지고 안내 한 줄이 나오며, 사용자가 켠 것은 저장되고, 이미 켜진 공급자를 바꿀 때는 스위치를 건드리지 않는다", async () => {
    const state = { settings: llmSettings({ provider: "none" }) };
    const calls = stubApi(routes(state, { "PUT /v1/workspaces/ws1/settings/llm": () => ({ body: state.settings }) }));
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    const table = await within(form).findByRole("table", { name: "지점별 모델" });
    expect(within(form).queryByText(/Opus 모델을 쓰는 작업은/)).toBeNull();
    fireEvent.click(within(form).getByLabelText("Claude CLI(개인 구독)"));
    expect(within(form).getByText(/Opus 모델을 쓰는 작업은/)).toBeInTheDocument();
    const opus = within(table).getAllByRole("checkbox").filter((b) => !(b as HTMLInputElement).checked);
    expect(opus).toHaveLength(1);
    fireEvent.click(opus[0]!);
    fireEvent.click(within(form).getByLabelText("Anthropic API"));
    expect(within(table).getAllByRole("checkbox").filter((b) => !(b as HTMLInputElement).checked)).toHaveLength(0);
    fireEvent.click(within(form).getByLabelText("끔(보내지 않음)"));
    fireEvent.click(within(form).getByLabelText("Claude CLI(개인 구독)"));
    expect(within(table).getAllByRole("checkbox").filter((b) => !(b as HTMLInputElement).checked)).toHaveLength(1);
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
  });
});
