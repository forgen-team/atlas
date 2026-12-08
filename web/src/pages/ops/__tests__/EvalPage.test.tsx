import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { renderApp } from "@/src/test/api";
import { openMenu } from "@/src/test/menu";
import { stubApi, Where, WS, type ApiCall } from "@/src/pages/knowledge/__tests__/fixtures";
import type { Distribution, EvalItem, EvalResult, EvalRun, Metric } from "../eval/api";

afterEach(() => vi.unstubAllGlobals());

const LABELS: Array<[Distribution["type"], string, number]> = [["flow", "시스템 흐름", 8], ["policy", "정책·규칙", 10], ["impact", "변경 영향", 8],
  ["history", "히스토리·이유", 6], ["owner", "사람·소유권", 4], ["trap", "함정", 4]];

function dist(items: EvalItem[]): Distribution[] {
  return LABELS.map(([type, label, target]) => ({ type, label, target, count: items.filter((i) => i.type === type).length }));
}

const ITEM: EvalItem = { id: "i1", type: "policy", question: "토큰 유효 시간은?", expected: "30분", refs: ["src/auth/token.ts"], answerable: true, change: [], breaks: [], note: "예시 문항" };
const TRAP: EvalItem = { id: "i2", type: "trap", question: "배포 승인 회의 주기는?", expected: "", refs: [], answerable: false, change: [], breaks: [], note: "" };

const RUN: EvalRun = {
  id: "r1", state: "done", startedAt: "2026-11-26T00:00:00Z", total: 2, done: 2, judged: 0,
  config: { pilot: true, repeat: 2, noLlm: true, provider: "none", model: "claude-opus-5-5", llm: false, snapshotGroup: "snap1", itemIds: ["i1", "i2"] },
};

const evidence = (id: string, quote: string) => ({ id: "", kind: "code_span", state: "live" as const, quote, locator: { repo: "auth", path: `src/${id}.ts`, startLine: 1, endLine: 2 } });

function result(item: EvalItem, ord: number): EvalResult {
  return {
    ord, item, turnId: `t${ord}`, turn2Id: `u${ord}`, error: undefined, judgment: null,
    facts: { mode: "pack_only", packItems: 2, citations: 2, citationsPassed: 2, failed: [], claims: [], autoUnknown: false, set: ["a"], set2: ["a"], repeated: true, breaks: [], impactNodes: 0 },
    turn: {
      id: `t${ord}`, threadId: "th", question: item.question, createdAt: "2026-11-26T00:00:00Z",
      pack: { question: item.question, snapshotGroup: "snap1", concepts: [], hash: "h", items: [
        { ref: "E1", source: "code", score: 9, matched: ["token"], label: "src/auth/token.ts:1-2", evidence: evidence("token", "const ttl = 30;") },
        { ref: "E2", source: "code", score: 5, matched: [], label: "src/ui/button.ts:1", evidence: evidence("button", "export const Button") },
      ] },
      answer: { mode: "pack_only", reason: "no_llm", claims: [], unknowns: [], unseen: [], removed: [], removedEvidence: 0, removedClaims: 0 },
    },
  };
}

function metric(key: string, label: string, status: Metric["status"], display: string, auto = false): Metric {
  return { key, label, definition: `${label} 정의`, target: "≥ 90%", value: null, num: 0, den: 0, display, status, auto, estimated: true };
}

const METRICS = {
  run: RUN,
  metrics: {
    items: 2, judged: 0, pending: 2, errors: 0, verdict: "pending" as const,
    metrics: [
      metric("citation", "인용 기계 검증 통과율", "pass", "100% (4/4)", true), metric("evidence", "근거 정확도", "pending", "판정 대기"),
      metric("codePrecision", "'코드로 확인됨' 정밀도", "na", "—"), metric("calibration", "등급 보정", "na", "—"),
      metric("unknown", "모름 정직성", "pending", "판정 대기"), metric("correctness", "정답성", "pending", "판정 대기"),
      metric("usefulness", "유용성", "pending", "판정 대기"), metric("impactRecall", "변경 영향 재현율", "fail", "50% (1/2)", true),
      metric("reproducibility", "재현성", "pass", "100% (2/2)", true),
    ],
  },
};

function base(extra: Record<string, unknown> = {}) {
  return {
    "GET /v1/workspaces": { workspaces: [WS] },
    "GET /v1/workspaces/ws1/sources": { sources: [] },
    "GET /v1/workspaces/ws1/review-queue/counts": { counts: { recheck: 0, conflicts: 0, questions: 0, unreviewed: 0 }, badge: 0 },
    "GET /v1/workspaces/ws1/settings/llm": { provider: "none", points: [] },
    "GET /v1/workspaces/ws1/eval/runs": { runs: [RUN] },
    ...extra,
  } as Record<string, object>;
}

describe("eval screen", () => {
  it("filters the drafts nobody confirmed and marks one confirmed", async () => {
    const DRAFT: EvalItem = { ...TRAP, id: "i3", question: "PR 12 은 무엇을 바꿨나?", note: "자동 초안 · 출처 pr shop-backend#12 · 사람 확인 전" };
    const state = { items: [ITEM, DRAFT] };
    const calls = stubApi(base({
      "GET /v1/workspaces/ws1/eval/items": () => ({ body: { items: state.items, distribution: dist(state.items) } }),
      "PUT /v1/workspaces/ws1/eval/items/i3": (call: ApiCall) => {
        const saved = { ...(call.body as EvalItem), id: "i3" };
        state.items = [ITEM, saved];
        return { body: saved };
      },
    }));
    renderApp("/ops/eval");
    const list = await screen.findByRole("list", { name: "문항 목록" });
    expect(within(list).getAllByRole("listitem")).toHaveLength(2);
    expect(within(list).getByText("사람 확인 전")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("radio", { name: "사람 확인 전 1" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "문항 목록" })).getAllByRole("listitem")).toHaveLength(1));
    // 행 오른쪽 = 편집 아이콘 1 + ⋯(확인함으로 표시 · 삭제) — 점검 A9
    expect(screen.queryByRole("button", { name: "확인함으로 표시" })).toBeNull();
    const menu = await openMenu(screen.getByRole("button", { name: `문항 동작: ${DRAFT.question}` }));
    fireEvent.click(within(menu).getByRole("menuitem", { name: "확인함으로 표시" }));
    await waitFor(() => expect(calls.some((c) => c.method === "PUT" && (c.body as EvalItem).note === "자동 초안 · 출처 pr shop-backend#12")).toBe(true));
    expect(await screen.findByText("조건에 맞는 문항이 없어요.")).toBeInTheDocument();
    expect(screen.getByRole("radio", { name: "확인된 것 2" })).toBeInTheDocument();
  });

  it("shows the distribution against the 8/10/8/6/4/4 target and adds an item", async () => {
    const state = { items: [ITEM] };
    const calls = stubApi(base({
      "GET /v1/workspaces/ws1/eval/items": () => ({ body: { items: state.items, distribution: dist(state.items) } }),
      "POST /v1/workspaces/ws1/eval/items": (call: ApiCall) => {
        const added = { ...(call.body as EvalItem), id: "i9" };
        state.items = [...state.items, added];
        return { status: 201, body: added };
      },
    }));
    renderApp("/ops/eval");
    const chips = await screen.findByRole("list", { name: "유형별 배분" });
    expect(within(chips).getByRole("checkbox", { name: /정책·규칙\s*1\/10/ })).toBeInTheDocument();
    expect(within(chips).getByRole("checkbox", { name: /함정\s*0\/4/ })).toBeInTheDocument();
    expect(screen.getByText((_, el) => el?.tagName === "P" && el.textContent === "문항 1 / 목표 40")).toBeInTheDocument();
    expect(screen.getByRole("note").textContent).toMatch(/AI 가 꺼져 있어요 — 설정 > AI 에서 켜세요.*근거 묶음만 평가/);

    fireEvent.click(screen.getByRole("button", { name: "문항 추가" }));
    const form = screen.getByRole("form", { name: "문항 추가" });
    // TODO(forgen-ui): Select 트리거가 role="combobox" 이고 옵션이 role="option" 으로 열린다고 가정 — 실행해 확인 필요
    fireEvent.click(within(form).getByRole("combobox", { name: "유형" }));
    fireEvent.click(await screen.findByRole("option", { name: "변경 영향" }));
    fireEvent.change(within(form).getByLabelText("질문"), { target: { value: "token.ts 를 바꾸면?" } });
    fireEvent.change(within(form).getByLabelText("정답 요지"), { target: { value: "로그인" } });
    fireEvent.change(within(form).getByLabelText("바꿀 곳"), { target: { value: "src/auth/token.ts\n" } });
    fireEvent.change(within(form).getByLabelText("깨지는 곳"), { target: { value: "login.ts\n\n session.ts " } });
    fireEvent.click(within(form).getByRole("button", { name: "추가" }));
    await waitFor(() => expect(within(screen.getByRole("list", { name: "유형별 배분" })).getByRole("checkbox", { name: /변경 영향\s*1\/8/ })).toBeInTheDocument());
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({
      type: "impact", question: "token.ts 를 바꾸면?", expected: "로그인", refs: [], answerable: true,
      change: ["src/auth/token.ts"], breaks: ["login.ts", "session.ts"], note: "",
    });
    expect(screen.getByRole("list", { name: "문항 목록" }).children).toHaveLength(2);
  });

  it("judges one item at a time from the keyboard and saves the verdict", async () => {
    const calls = stubApi(base({
      "GET /v1/workspaces/ws1/eval/runs/r1": { run: RUN, results: [result(ITEM, 0), result(TRAP, 1)] },
      "GET /v1/workspaces/ws1/eval/runs/r1/metrics": METRICS,
      "PUT /v1/workspaces/ws1/eval/runs/r1/items/i1/judgment": (call: ApiCall) => ({ body: { ...(call.body as object), judgedAt: "2026-11-26T01:00:00Z" } }),
    }));
    renderApp("/ops/eval?run=r1", <Where />);
    const panel = await screen.findByRole("region", { name: "판정 1 / 2" });
    expect(within(panel).getByText("토큰 유효 시간은?")).toBeInTheDocument();
    expect(within(panel).getByText("30분")).toBeInTheDocument();
    fireEvent.click(within(within(panel).getByRole("group", { name: "E1 뒷받침 여부" })).getByRole("checkbox", { name: "뒷받침함" }));
    fireEvent.click(within(within(panel).getByRole("group", { name: "E2 뒷받침 여부" })).getByRole("checkbox", { name: "아님" }));
    fireEvent.keyDown(panel, { key: "q" });
    fireEvent.keyDown(panel, { key: "4" });
    expect(within(within(panel).getByRole("group", { name: "정답성" })).getByRole("checkbox", { name: /맞음/ })).toBeChecked();
    fireEvent.keyDown(panel, { key: "s" });
    expect(await screen.findByRole("region", { name: "판정 2 / 2" })).toBeInTheDocument();
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
      correctness: "correct", usefulness: 4, saidUnknown: false, claims: [], note: "",
      evidence: [{ claim: -1, ref: "E1", supports: true }, { claim: -1, ref: "E2", supports: false }],
    });
  });

  it("shows the nine metrics against their pass lines, pending judgments marked", async () => {
    stubApi(base({
      "GET /v1/workspaces/ws1/eval/runs/r1": { run: RUN, results: [result(ITEM, 0), result(TRAP, 1)] },
      "GET /v1/workspaces/ws1/eval/runs/r1/metrics": METRICS,
    }));
    renderApp("/ops/eval?run=r1");
    const list = await screen.findByRole("list", { name: "지표" });
    const rows = within(list).getAllByRole("listitem");
    expect(rows).toHaveLength(9);
    expect(within(rows[0]).getByText("[실측·자동]")).toBeInTheDocument();
    expect(within(rows[0]).getByText("통과")).toHaveClass("text-success");
    expect(within(rows[1]).getByText("사용자 판정 대기")).toHaveClass("text-warning");
    expect(within(rows[7]).getByText("미달")).toHaveClass("text-danger");
    expect(within(rows[2]).getByText("해당 없음")).toBeInTheDocument();
    expect(within(rows[1]).getByText(/합격선 ≥ 90% \[추정\]/)).toBeInTheDocument();
    expect(screen.getByText("판정 대기 2")).toBeInTheDocument();
  });
});
