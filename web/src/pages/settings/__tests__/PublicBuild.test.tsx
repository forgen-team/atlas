import { screen, waitFor, within } from "@testing-library/react";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import { settings } from "@/src/shared/i18n/dict/settings";
import { buildCommands } from "@/src/app/commands";
import { legacyPlace } from "@/src/app/LegacyRedirect";
import { titleFor } from "@/src/app/sections";

// 공개 빌드(`npm run build`): __WITEMS__·__PUNISHER__ 꺼짐. 모듈을 읽을 때 정해지는 값(설정 행·훅 고르기)도 꺼진 쪽으로 읽게
// import 보다 먼저 바꾸고, 렌더 때 읽는 값은 테스트마다 다시 바꾼다(vitest.setup 이 테스트 뒤에 되돌린다).
const off = () => { vi.stubGlobal("__WITEMS__", false); vi.stubGlobal("__PUNISHER__", false); };
vi.hoisted(() => { const g = globalThis as Record<string, unknown>; g.__WITEMS__ = false; g.__PUNISHER__ = false; });
beforeEach(off);

const WS = { id: "ws1", name: "Acme Shop", dbFile: "ws1.db", createdAt: "2026-11-25T00:00:00Z" };

describe("공개 빌드", () => {
  it("설정 허브에 복습으로 보내기 행이 없고 수집 설명에 맥 연결이 없다", async () => {
    mockApi({ "GET /v1/mode": { mode: "standalone" }, "GET /v1/workspaces": { workspaces: [] } });
    renderApp("/settings");
    const list = await screen.findByRole("list", { name: "설정 항목" });
    expect(within(list).getAllByRole("link").map((a) => a.getAttribute("href"))).toEqual(["/settings/collect", "/settings/noise", "/settings/users", "/settings/ai"]);
    expect(within(list).queryByText(/맥 연결/)).toBeNull();
  });

  it("/settings/export 는 찾는 화면이 없다", async () => {
    mockApi({ "GET /v1/mode": { mode: "standalone" }, "GET /v1/workspaces": { workspaces: [WS] } });
    renderApp("/settings/export");
    expect(await screen.findByText("찾는 화면이 없어요")).toBeInTheDocument();
  });

  // oss-r6 N11: 골든 세트 평가 화면은 사내 도구라 공개판에 없다(같은 일은 CLI `atlas eval`).
  it("/ops/eval 은 찾는 화면이 없고 ⌘K 명령·옛 주소 넘김에도 없다", async () => {
    mockApi({ "GET /v1/mode": { mode: "standalone" }, "GET /v1/workspaces": { workspaces: [WS] } });
    renderApp("/ops/eval");
    expect(await screen.findByText("찾는 화면이 없어요")).toBeInTheDocument();
    expect(buildCommands(undefined).some((c) => c.id === "eval" || c.href?.startsWith("/ops"))).toBe(false);
    expect(legacyPlace("/settings/eval", "?run=x")).toEqual({ href: "/" });
    expect(titleFor("/ops/eval")).toBe(titleFor("/nope"));
  });

  it("설정 › 수집에 Witems 연결 구역이 없고 /publish/full 을 부르지 않는다", async () => {
    const calls = mockApi({
      "GET /v1/mode": { mode: "standalone" },
      "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/workspaces/ws1/sources": { sources: [] },
      "GET /v1/workspaces/ws1/jobs": { jobs: [] },
    });
    renderApp("/settings/collect");
    expect(await screen.findByRole("list", { name: "작업 공간" })).toBeInTheDocument();
    expect(screen.queryByText("Witems 연결")).toBeNull();
    expect(screen.getByRole("link", { name: "새 작업 공간" })).toBeInTheDocument();
    await waitFor(() => expect(calls.some((c) => c.url.includes("/workspaces/ws1/jobs"))).toBe(true));
    expect(calls.some((c) => c.url.includes("publish/full") || c.url.includes("witems-link"))).toBe(false);
  });

  // QA-05: claude-gateway 는 Witems 전용 공급자 — 공개 빌드의 공급자 고르기·"외부로 나가는 것" 표에 이름이 없다(표는 서버 /v1/llm/status 가 채운다).
  it("설정 › AI 에 claude-gateway 공급자가 보이지 않는다", async () => {
    mockApi({
      "GET /v1/mode": { mode: "standalone" },
      "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/llm/status": {
        claudeCli: { installed: true, loggedIn: true },
        providers: [
          { name: "claudecli", label: "Claude CLI(개인 구독)", destination: "Anthropic", note: "약관", available: true },
          { name: "anthropic", label: "Anthropic API(API 키)", destination: "https://api.anthropic.com (Anthropic API)", note: "약관", available: false },
          { name: "none", label: "끔(보내지 않음)", destination: "", note: "", available: true },
        ],
      },
      "GET /v1/workspaces/ws1/settings/llm": {
        provider: "gateway", points: [], maxCallsPerDay: 300, maxUsdPerDay: 5, deny: { paths: [], channels: [], projectKeys: [] },
        gatewayUrl: "http://claude-gateway:8080", anthropicKey: { set: false }, gatewayToken: { set: false }, destination: "",
        journeyAutoLimit: 20, journeyRetryLimit: 3, outputLanguage: "en", outputLanguageSetting: "en", outputLanguageSource: "stored",
        consent: null, consentValid: false, today: { calls: 0, costUsd: 0 },
      },
      "GET /v1/workspaces/ws1/egress": { rows: [] },
    });
    renderApp("/settings/ai");
    const form = await screen.findByRole("form", { name: "AI 설정" });
    expect(within(form).getByRole("radio", { name: "Anthropic API" })).toBeInTheDocument();
    expect(document.body.textContent).not.toMatch(/claude-gateway/);
    expect(screen.queryByLabelText("게이트웨이 주소")).toBeNull();
  });

  // 사전은 빌드 종류와 상관없이 번들에 다 들어간다 — 이름이 사전에 있으면 공개 바이너리에 남는다(make check-public).
  it("설정 사전에 claude-gateway 이름이 없다", () => {
    expect(JSON.stringify(settings)).not.toMatch(/claude-gateway/);
  });
});
