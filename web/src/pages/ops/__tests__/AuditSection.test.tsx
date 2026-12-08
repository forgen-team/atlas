import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderApp } from "@/src/test/api";
import { stubApi, WS, type ApiCall } from "@/src/pages/knowledge/__tests__/fixtures";
import type { AuditMetric, AuditRun } from "../eval/audit-api";

afterEach(() => vi.unstubAllGlobals());

function metric(key: string, label: string, value: number | null, extra: Partial<AuditMetric> = {}): AuditMetric {
  return {
    key, label, definition: `${label} 정의`, status: value === null ? "no_data" : "ok", value, num: 0, den: 0,
    display: value === null ? "자료 없음" : `${Math.round(value * 1000) / 10}%`, condition: `${label} 조건`, higherIsBetter: true, ...extra,
  };
}

function run(id: string, at: string, metrics: AuditMetric[], state: AuditRun["state"] = "done"): AuditRun {
  return { id, state, trigger: "daily", startedAt: at, report: { metrics, timingsMs: {} } };
}

const OLD = run("a1", "2026-11-24T00:00:00Z", [metric("impactRecall", "영향 재현율(실제 PR)", 0.8), metric("routes", "라우트 수 교차 확인", 0.05, { higherIsBetter: false })]);
const NEW = run("a2", "2026-11-25T00:00:00Z", [
  metric("impactRecall", "영향 재현율(실제 PR)", 0.9),
  metric("routes", "라우트 수 교차 확인", 0.1, { higherIsBetter: false }),
  metric("golden", "골든 세트(마지막 평가)", null, { reason: "완료된 평가 실행이 없음" }),
]);

function base(extra: Record<string, unknown> = {}) {
  return {
    "GET /v1/workspaces": { workspaces: [WS] },
    "GET /v1/workspaces/ws1/sources": { sources: [] },
    "GET /v1/workspaces/ws1/review-queue/counts": { counts: { recheck: 0, conflicts: 0, questions: 0, unreviewed: 0 }, badge: 0 },
    "GET /v1/workspaces/ws1/settings/llm": { provider: "none", points: [] },
    "GET /v1/workspaces/ws1/eval/items": { items: [], distribution: [] },
    "GET /v1/workspaces/ws1/eval/runs": { runs: [] },
    "GET /v1/workspaces/ws1/audit/settings": { daily: true },
    ...extra,
  } as Record<string, object>;
}

describe("auto audit on the eval screen", () => {
  it("shows the latest values, the change since the previous run, the trend and the conditions", async () => {
    stubApi(base({ "GET /v1/workspaces/ws1/audit/runs": { runs: [NEW, OLD] } }));
    renderApp("/ops/eval");
    const list = await screen.findByRole("list", { name: "자동 점검 지표" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(3);
    expect(within(rows[0]).getByText("90%")).toBeInTheDocument();
    expect(within(rows[0]).getByText("이전 대비 +10%p (좋아짐)")).toBeInTheDocument();
    expect(within(rows[0]).getByText("측정 조건: 영향 재현율(실제 PR) 조건")).toBeInTheDocument();
    expect(within(rows[0]).getByRole("img", { name: /영향 재현율\(실제 PR\) 추세/ })).toBeInTheDocument();
    expect(within(rows[0]).getByText("[추정]")).toBeInTheDocument();
    // lower is better for the route difference: going up is worse
    expect(within(rows[1]).getByText("이전 대비 +5%p (나빠짐)")).toBeInTheDocument();
    expect(within(rows[2]).getByText("자료 없음")).toBeInTheDocument();
    expect(within(rows[2]).getByText("건너뜀: 완료된 평가 실행이 없음")).toBeInTheDocument();
    expect(screen.getByText(/마지막 점검 .* · 매일 · 완료/)).toBeInTheDocument();
  });

  it("does not compare a metric across judging versions", async () => {
    const strict = run("a4", "2026-11-30T00:00:00Z", [
      metric("policySupport", "정책 후보 뒷받침률", 0.02, { version: 2 }),
      metric("routes", "라우트 수 교차 확인", 0.1, { higherIsBetter: false }),
    ]);
    const lenient = run("a3", "2026-11-29T00:00:00Z", [
      metric("policySupport", "정책 후보 뒷받침률", 0.22),
      metric("routes", "라우트 수 교차 확인", 0.05, { higherIsBetter: false }),
    ]);
    stubApi(base({ "GET /v1/workspaces/ws1/audit/runs": { runs: [strict, lenient] } }));
    renderApp("/ops/eval");
    const rows = within(await screen.findByRole("list", { name: "자동 점검 지표" })).getAllByRole("listitem");
    expect(within(rows[0]).getByText("이전 없음")).toBeInTheDocument();
    expect(within(rows[0]).queryByRole("img")).not.toBeInTheDocument();
    expect(within(rows[1]).getByText("이전 대비 +5%p (나빠짐)")).toBeInTheDocument();
  });

  it("keeps impact judging version 2 and 3 apart (ranking changed) but compares 3 with 3", async () => {
    const at10 = (v: number, version: number) => metric("impactRecallAt10", "영향 재현율@10(실제 PR)", v, { version });
    const v3b = run("a7", "2026-12-02T00:00:00Z", [at10(0.35, 3)]);
    const v3a = run("a6", "2026-12-01T00:00:00Z", [at10(0.3, 3)]);
    const v2 = run("a5", "2026-11-30T00:00:00Z", [at10(0.9, 2)]);
    stubApi(base({ "GET /v1/workspaces/ws1/audit/runs": { runs: [v3a, v2] } }));
    const first = renderApp("/ops/eval");
    let rows = within(await screen.findByRole("list", { name: "자동 점검 지표" })).getAllByRole("listitem");
    expect(within(rows[0]).getByText("이전 없음")).toBeInTheDocument();
    expect(within(rows[0]).queryByRole("img")).not.toBeInTheDocument();
    first.unmount();

    stubApi(base({ "GET /v1/workspaces/ws1/audit/runs": { runs: [v3b, v3a, v2] } }));
    renderApp("/ops/eval");
    rows = within(await screen.findByRole("list", { name: "자동 점검 지표" })).getAllByRole("listitem");
    expect(within(rows[0]).getByText("이전 대비 +5%p (좋아짐)")).toBeInTheDocument();
    expect(within(rows[0]).queryByText(/-55%p/)).not.toBeInTheDocument();
  });

  it("starts a run and toggles the daily switch", async () => {
    const state = { runs: [] as AuditRun[] };
    const calls = stubApi(base({
      "GET /v1/workspaces/ws1/audit/runs": () => ({ body: { runs: state.runs } }),
      "POST /v1/workspaces/ws1/audit": () => {
        const r = run("a3", "2026-11-26T00:00:00Z", [], "queued");
        state.runs = [r];
        return { status: 202, body: r };
      },
      "PUT /v1/workspaces/ws1/audit/settings": (call: ApiCall) => ({ body: call.body }),
    }));
    renderApp("/ops/eval");
    expect(await screen.findByText(/아직 점검한 적이 없어요/)).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "지금 점검" }));
    expect(await screen.findByRole("button", { name: "점검 중…" })).toBeDisabled();
    expect(calls.some((c) => c.method === "POST" && c.url.pathname === "/v1/workspaces/ws1/audit")).toBe(true);

    const daily = screen.getByRole("checkbox", { name: /매일 한 번 자동 점검/ });
    await waitFor(() => expect(daily).toBeChecked());
    fireEvent.click(daily);
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ daily: false }));
  });

  it("asks for question drafts and says when the server does not support it yet", async () => {
    const calls = stubApi(base({ "GET /v1/workspaces/ws1/audit/runs": { runs: [] } }));
    renderApp("/ops/eval");
    fireEvent.click(await screen.findByRole("button", { name: "문항 초안 만들기" }));
    expect(await screen.findByText("문항 초안 만들기는 아직 지원 안 돼요.")).toBeInTheDocument();
    expect(calls.find((c) => c.url.pathname === "/v1/workspaces/ws1/eval/draft")?.body).toEqual({ from: ["issue", "doc", "slack_msg", "pr"], max: 40 });
  });

  it("starts drafting when the server supports it", async () => {
    stubApi(base({
      "GET /v1/workspaces/ws1/audit/runs": { runs: [] },
      "POST /v1/workspaces/ws1/eval/draft": () => ({ status: 202, body: { jobId: "j1" } }),
    }));
    renderApp("/ops/eval");
    fireEvent.click(await screen.findByRole("button", { name: "문항 초안 만들기" }));
    expect(await screen.findByText(/문항 초안을 만들고 있어요\(작업 j1\)/)).toBeInTheDocument();
    expect(screen.queryByText("문항 초안 만들기는 아직 지원 안 돼요.")).not.toBeInTheDocument();
  });
});
