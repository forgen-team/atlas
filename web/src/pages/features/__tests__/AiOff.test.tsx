import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import type { FeatureDetail } from "../api";
import { featureApi, ORDERS } from "./fixtures";

// AI 가 꺼져 있으면 모든 AI 버튼이 같은 모양: 비활성 + 짧은 까닭 + 설정 › AI 링크 하나(oss-r6 N7). 판단은 서버의 지점별 sends.
const points = (sends: boolean) => ({
  points: ["L2", "L9", "L10"].map((point) => ({ point, label: point, model: "", defaultModel: "m", enabled: true, sends })),
});

const FEATURE: FeatureDetail = {
  ...ORDERS,
  journeys: [{ id: "j1", name: "주문하기", file: "fe:src/Order.vue", routes: [ORDERS.main] }],
  rules: [{ id: "r1", text: "orderCheck → error", readable: false, status: "unreviewed" }],
};

const api = (sends: boolean, extra: Record<string, unknown> = {}) => featureApi({
  "GET /v1/workspaces/ws1/settings/llm": points(sends),
  "GET /v1/workspaces/ws1/features/orders": FEATURE,
  "GET /v1/workspaces/ws1/features": { features: [ORDERS] },
  ...extra,
});

describe("AI 꺼짐일 때 AI 버튼", () => {
  it("기능 페이지: [업무 말로 풀어 보기]·[문장으로 바꾸기] 가 비활성이고 각각 설정 › AI 링크를 단다 — 누르지 못한다", async () => {
    const calls = mockApi(api(false));
    renderApp("/features/orders");
    const story = await screen.findByRole("button", { name: "업무 말로 풀어 보기(AI)" });
    await waitFor(() => expect(story).toBeDisabled());
    const rules = screen.getByRole("button", { name: "문장으로 바꾸기(AI)" });
    expect(rules).toBeDisabled();
    const links = screen.getAllByRole("link", { name: "AI 켜기" });
    expect(links).toHaveLength(2);
    for (const link of links) { expect(link).toHaveAttribute("href", "/settings/ai"); }
    expect(story).toHaveAccessibleDescription("AI 가 꺼져 있어요. AI 켜기");
    fireEvent.click(story);
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("기능 페이지: AI 가 켜져 있으면 버튼이 살아 있고 링크가 없다", async () => {
    mockApi(api(true));
    renderApp("/features/orders");
    const story = await screen.findByRole("button", { name: "업무 말로 풀어 보기(AI)" });
    await waitFor(() => expect(screen.queryByRole("link", { name: "AI 켜기" })).toBeNull());
    expect(story).toBeEnabled();
    expect(screen.getByRole("button", { name: "문장으로 바꾸기(AI)" })).toBeEnabled();
  });

  it("설명 쓰기가 실패하면 조용히 넘어가지 않고 까닭을 보인다", async () => {
    mockApi(api(true, { "POST /v1/workspaces/ws1/flow/journeys/j1/narrate": () => ({ status: 409, body: { error: { code: "CONSENT_REQUIRED", message: "consent" } } }) }));
    renderApp("/features/orders");
    fireEvent.click(await screen.findByRole("button", { name: "업무 말로 풀어 보기(AI)" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
  });

  it("기능 목록: 머리에 AI 동작을 두지 않고 본문에 비활성 버튼 둘과 설정 › AI 링크 하나", async () => {
    mockApi(api(false));
    renderApp("/");
    const link = await screen.findByRole("link", { name: "AI 켜기" });
    expect(link).toHaveAttribute("href", "/settings/ai");
    const row = link.closest("div")!;
    expect(within(row).getByRole("button", { name: "AI로 업무 이름 짓기" })).toBeDisabled();
    expect(within(row).getByRole("button", { name: "AI로 업무 묶음 만들기" })).toBeDisabled();
    // 머리 ⋯ 메뉴(닫힌 메뉴도 DOM 에 있다)에는 AI 동작이 없다
    expect(screen.queryAllByRole("menuitem", { name: /AI로/, hidden: true })).toHaveLength(0);
  });

  it("기능 목록: AI 가 켜져 있으면 본문에 꺼짐 줄이 없다", async () => {
    mockApi(api(true));
    renderApp("/");
    await screen.findByRole("link", { name: /주문/ });
    await waitFor(() => expect(screen.queryAllByRole("menuitem", { name: "AI로 업무 이름 짓기", hidden: true }).length).toBeGreaterThan(0));
    expect(screen.queryByRole("link", { name: "AI 켜기" })).toBeNull();
    expect(screen.queryByRole("button", { name: "AI로 업무 이름 짓기" })).toBeNull();
  });
});

describe("기능 카드의 줄 설명(oss-r6 N8)", () => {
  it("흐름 줄·챙길 사람·주의할 규칙에 짧은 라벨과 툴팁이 있다", async () => {
    const card = { ...ORDERS, cards: ["c1", "c2"], people: [{ name: "kim", why: "owner" }] } as unknown as FeatureDetail;
    mockApi(api(true, { "GET /v1/workspaces/ws1/features": { features: [card] } }));
    renderApp("/");
    const link = await screen.findByRole("link", { name: /주문/ });
    expect(within(link).getByText("흐름:")).toHaveClass("sr-only");
    expect(within(link).getByText("흐름:").parentElement).toHaveAttribute("title", "화면 → 하는 일 → 쓰거나 읽는 데이터");
    expect(within(link).getByText("챙길 사람: kim")).toHaveAttribute("title", "담당 기록이나 최근 커밋한 사람");
    expect(within(link).getByText("주의할 규칙 2")).toHaveAttribute("title", "이 기능 코드에서 찾은 규칙");
  });
});
