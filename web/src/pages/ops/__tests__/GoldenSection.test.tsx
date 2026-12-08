import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { setWitemsRuntime } from "@/src/shared/config/runtime";
import { renderApp } from "@/src/test/api";
import { stubApi, WS, type ApiCall } from "@/src/pages/knowledge/__tests__/fixtures";
import type { GoldenItem, GoldenJudgment, GoldenQueue } from "../eval/golden-api";

afterEach(() => {
  vi.unstubAllGlobals();
  setWitemsRuntime(null);
});

const item = (kind: GoldenItem["kind"], key: string, title: string): GoldenItem => ({
  kind, key, title, ref: { path: "src/a.ts", line: 3 }, lines: [{ label: "조건", text: "x > LIMIT", where: "be:src/a.ts:3" }], judgment: null,
});

const QUEUE: GoldenQueue = {
  params: { seed: "atlas-golden-v1", policy: 20, impact: 20, answer: 20 },
  items: [item("policy", "p1", "한도 초과 거절"), item("policy", "p2", "만료일 검사"), item("impact", "i1", "be:src/b.ts")],
  progress: [
    { kind: "policy", label: "정책 후보", sampled: 2, judged: 0 },
    { kind: "impact", label: "영향 결과", sampled: 1, judged: 0 },
    { kind: "answer", label: "질문 답", sampled: 0, judged: 0, empty: "완료된 평가 실행이 없음" },
  ],
  summary: { all: { confirmed: 0, rejected: 0, unsure: 0, value: null }, kinds: [] },
};

function routes(extra: Record<string, unknown> = {}) {
  return {
    "GET /v1/workspaces": { workspaces: [WS] },
    "GET /v1/workspaces/ws1/sources": { sources: [] },
    "GET /v1/workspaces/ws1/review-queue/counts": { counts: { recheck: 0, conflicts: 0, questions: 0, unreviewed: 0 }, badge: 0 },
    "GET /v1/workspaces/ws1/settings/llm": { provider: "none", points: [] },
    "GET /v1/workspaces/ws1/eval/items": { items: [], distribution: [] },
    "GET /v1/workspaces/ws1/eval/runs": { runs: [] },
    "GET /v1/workspaces/ws1/audit/runs": { runs: [] },
    "GET /v1/workspaces/ws1/audit/settings": { daily: true },
    ...extra,
  } as Record<string, object>;
}

const judged = (call: ApiCall): GoldenJudgment => {
  const b = call.body as { kind: GoldenItem["kind"]; key: string; verdict: GoldenJudgment["verdict"]; note: string };
  return { ...b, ref: {}, origin: "local", judgedAt: "2026-11-28T00:00:00Z" };
};

describe("golden-set judgment queue", () => {
  it("judges with the keyboard (A 승인 · X 버림 + 메모 · Z 되돌리기) and shows the progress", async () => {
    const calls = stubApi(routes({
      "GET /v1/workspaces/ws1/golden/queue": QUEUE,
      "PUT /v1/workspaces/ws1/golden/judgments": (call: ApiCall) => ({ body: judged(call) }),
      "POST /v1/workspaces/ws1/golden/judgments/undo": { judgment: null },
    }));
    renderApp("/ops/eval");
    const progress = await screen.findByRole("list", { name: "판정 진행" });
    expect(within(progress).getByText(/완료된 평가 실행이 없음/)).toBeInTheDocument();
    // QA-43: the head totals the same things the card counts (all kinds: 3 samples, none judged)
    expect(within(progress).getByText("전체").textContent).toBe("전체 0/3");
    expect(within(progress).getByText("정책 후보").textContent).toBe("정책 후보 0/2");
    const card = screen.getByRole("region", { name: "판정 1 / 3" });
    expect(within(card).getByText("1 / 3 · 판정 0")).toBeInTheDocument();
    expect(within(card).getByText("한도 초과 거절")).toBeInTheDocument();
    expect(within(card).getByText("be:src/a.ts:3")).toBeInTheDocument();

    fireEvent.keyDown(card, { key: "a" });
    const second = await screen.findByRole("region", { name: "판정 2 / 3" });
    expect(within(second).getByText("만료일 검사")).toBeInTheDocument();
    const puts = () => calls.filter((c) => c.method === "PUT");
    expect(puts()[0].body).toMatchObject({ kind: "policy", key: "p1", verdict: "confirmed", note: "", ref: { path: "src/a.ts", line: 3 } });

    fireEvent.change(within(second).getByRole("textbox", { name: "메모" }), { target: { value: "검사만 있음" } });
    fireEvent.keyDown(second, { key: "x" });
    await waitFor(() => expect(puts()).toHaveLength(2));
    expect(puts()[1].body).toMatchObject({ key: "p2", verdict: "rejected", note: "검사만 있음" });
    const third = await screen.findByRole("region", { name: "판정 3 / 3" });

    // Z on an unjudged card takes back the last judgment and goes back to it.
    fireEvent.keyDown(third, { key: "z" });
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ kind: "policy", key: "p2" }));
    const back = await screen.findByRole("region", { name: "판정 2 / 3" });
    await waitFor(() => expect(within(back).getByRole("button", { name: "승인" })).toBeInTheDocument());
    expect(within(back).getByText("2 / 3 · 판정 1")).toBeInTheDocument();
  });

  it("shows only the reason in the Witems copy (no queue, no writes)", async () => {
    setWitemsRuntime({ basePath: "/apps/atlas", apiBase: "/apps-api/atlas/", portal: document.body, setTitle: () => {} });
    const r = routes();
    const calls = stubApi(Object.fromEntries(Object.entries(r).map(([k, v]) => [k.replace(" /v1/", " /apps-api/atlas/v1/"), v])));
    renderApp("/ops/eval");
    expect(await screen.findByText("판정은 맥 단독판에서 해요.")).toBeInTheDocument();
    expect(calls.some((c) => c.url.pathname.includes("/golden/"))).toBe(false);
    expect(screen.queryByRole("list", { name: "판정 진행" })).not.toBeInTheDocument();
  });
});
