import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useLocation } from "react-router-dom";
import { beforeEach, describe, expect, it, vi } from "vitest";
import { mockApi, renderApp, type Call } from "@/src/test/api";
import type { ImpactNode, ImpactRun } from "@/src/pages/code/impact/api";
import type { Feature } from "@/src/pages/features/api";
import type { AnswerSentence, AskThread, AskTurn } from "../api";
import { groupByFeature, runName } from "../featureGroups";
import { ByFeature } from "../ByFeature";
import { createQueryClient } from "@/src/app/App";
import { t } from "@/src/shared/i18n";

function Where() {
  const { pathname, search, hash } = useLocation();
  return <output data-testid="where">{`${pathname}${search}${hash}`}</output>;
}
const where = () => screen.getByTestId("where").textContent;

const feature = (over: Partial<Feature>): Feature => ({
  id: "orders", name: "주문", named: true, nameBy: "ai", words: null, areaName: "판매", main: "be:POST /orders",
  routes: [{ key: "be:POST /orders", label: "POST /orders", target: "be:src/routes/orders.ts#create", callers: 1 }],
  journeys: null, sources: ["be"], files: ["be:src/routes/orders.ts"], tables: null, cards: null, owners: null, changes: 1, window: "90d", people: null, mainTables: null, ...over,
});
const ORDERS = feature({});
const REFUNDS = feature({ id: "refunds", name: "환불", main: "be:POST /refunds", routes: [{ key: "be:POST /refunds", label: "POST /refunds", target: "be:src/routes/refunds.ts#create", callers: 1 }],
  files: ["be:src/routes/refunds.ts"], cards: ["c2"] });

const seed: ImpactNode = { id: "n1", fileId: 1, source: "be", path: "src/routes/orders.ts", symbol: "src/routes/orders.ts#create", depth: 0, score: 1 };
const refund: ImpactNode = { id: "n2", fileId: 2, source: "be", path: "src/routes/refunds.ts", symbol: "src/routes/refunds.ts#create", depth: 1, score: 0.8,
  via: { from: "n1", kind: "call_resolved", certainty: "static" } };
const loose: ImpactNode = { id: "n3", fileId: 3, source: "be", path: "src/util/money.ts", depth: 1, score: 0.4, via: { from: "n1", kind: "import", certainty: "file_import" } };
const testFile: ImpactNode = { id: "n4", fileId: 4, source: "be", path: "src/routes/orders.test.ts", depth: 1, score: 0.2, test: true, via: { from: "n1", kind: "call_resolved", certainty: "static" } };

const RUN: ImpactRun = {
  id: "run9", label: "be feature/x ← develop", state: "done", createdAt: "2026-12-09T00:00:00Z",
  input: { kind: "diff", source: "src1", base: "develop", head: "feature/x" },
  graph: {
    seeds: [seed], nodes: [refund, loose], uses: [], coupled: [], notes: [], truncated: false,
    policies: [{ cardId: "c1", title: "주문 금액은 0 보다 커야 한다", status: "confirmed", grade: "code", node: "n1" },
      { cardId: "c2", title: "환불은 7일 안에만", status: "confirmed", grade: "code", node: "n9" }],
    tests: { files: [testFile], untested: ["n2"] },
    unseen: { counts: {}, items: [], always: [] },
    diff: { source: "be", base: "develop", head: "feature/x", files: [{ path: "src/routes/orders.ts", status: "M", inIndex: true }] },
    stats: { seeds: 1, nodes: 2, files: 3, sources: 1, byDepth: { 1: 2 }, byCertainty: { static: 1 }, components: [], crossSources: 0 },
  },
};

const QUESTION = "주문 취소에 환불 사유를 추가하면 어디가 깨질까?";
const TARGETS = [
  { key: "be:src/routes/orders.ts#create", label: "be:src/routes/orders.ts#create", feature: "주문", featureId: "orders" },
  { key: "be:src/util/money.ts", label: "be:src/util/money.ts" },
];
const ANSWERED: AskTurn = {
  id: "tu1", threadId: "th1", question: QUESTION, prediction: "환불", targets: TARGETS, found: true, runId: "run9", state: "done", createdAt: "2026-12-09T09:00:00Z",
  answer: {
    status: "ok",
    items: [
      { section: "impact", text: "환불 생성이 주문 생성을 부른다.", grade: "code", refs: [1] },
      { section: "decide", text: "환불 사유도 취소 사유처럼 따로 저장할지 정해야 한다.", grade: "inferred", refs: [1] },
      { section: "risk", text: "환불 사유가 비면 환불 생성이 실패할 수 있다.", grade: "inferred", refs: [1, 2] },
      { section: "test", text: "환불 생성에 닿는 테스트가 없다.", grade: "inferred", refs: [2] },
    ],
    evidence: [{ n: 1, node: "n2", label: "be/src/routes/refunds.ts#create" }, { n: 2, node: "U1", label: "be/src/routes/refunds.ts#create" }],
    removed: [{ text: "x", reason: "unknown_id E99" }],
  },
};
const thread = (turns: AskTurn[]): AskThread => ({ id: "th1", title: QUESTION, createdAt: "2026-12-09T09:00:00Z", updatedAt: "2026-12-09T09:00:00Z", turnCount: turns.length, lastState: turns.at(-1)?.state, turns });

const MODE_S = { mode: "standalone" };
const MODE_W = { mode: "witems", readOnly: true };

function api(mode: object, extra: Record<string, unknown> = {}): Call[] {
  return mockApi({
    "GET /v1/mode": mode,
    "GET /v1/workspaces": { workspaces: [{ id: "ws1", name: "마켓", dbFile: "ws1.db", createdAt: "2026-12-01T00:00:00Z" }] },
    "GET /v1/workspaces/ws1/features": { features: [ORDERS, REFUNDS] },
    "GET /v1/workspaces/ws1/impact/threads?limit=20": { threads: [{ ...thread([ANSWERED]), turns: undefined }] },
    "GET /v1/workspaces/ws1/impact/threads/th1": thread([ANSWERED]),
    "GET /v1/workspaces/ws1/impact/runs/run9": RUN,
    "GET /v1/workspaces/ws1/sources": { sources: [{ id: "src1", workspaceId: "ws1", kind: "git", name: "be", enabled: true }] },
    "GET /v1/workspaces/ws1/impact/branches?source=src1": { branches: ["main", "develop", "feature/x"], default: "main" },
    "GET /v1/workspaces/ws1/impact/prs?q=&limit=20": { prs: [{ repo: "shop/be", number: 12, title: "환불 기간 늘리기", state: "OPEN", sourceBranch: "feature/r", destinationBranch: "develop" }] },
    ...extra,
  } as Record<string, object>);
}

/** POST /impact/ask → 차례 하나(질문 그대로), 스레드 th1. */
const askReply = (state: AskTurn["state"] = "finding") => (call: Call) => {
  const body = call.body as { question: string; threadId?: string };
  return { status: 202, body: { turn: { id: "tu9", threadId: body.threadId ?? "th1", question: body.question, targets: [], found: false, state, createdAt: "2026-12-09T09:01:00Z" } } };
};

beforeEach(() => {
  sessionStorage.clear();
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("min-width: 1024px"), media: query, onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  }));
});

const form = async () => within(await screen.findByRole("form", { name: "변경 영향 묻기" }));
const posts = (calls: Call[]) => calls.filter((c) => c.method === "POST");

async function attachBranch(f: ReturnType<typeof within>) {
  fireEvent.click(f.getByRole("button", { name: "브랜치 붙이기" }));
  const panel = within(f.getByRole("region", { name: "브랜치 붙이기" }));
  fireEvent.click(panel.getByRole("combobox", { name: "저장소" }));
  fireEvent.click(await screen.findByRole("option", { name: "be" }));
  fireEvent.change(panel.getByLabelText("바꾼 브랜치·커밋"), { target: { value: "feature/x" } });
  return panel;
}

describe("변경 영향 /impact — 자연어 한 칸", () => {
  it("입력은 질문 한 칸 + [PR 붙이기] [브랜치 붙이기] + 내 예상, 파일·심볼 입력 탭은 없다", async () => {
    api(MODE_S);
    renderApp("/impact");
    const f = await form();
    expect(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" })).toBeInTheDocument();
    expect(f.getByRole("group", { name: "대상 붙이기" })).toBeInTheDocument();
    expect(f.getByRole("button", { name: "PR 붙이기" })).toBeInTheDocument();
    expect(f.getByRole("button", { name: "브랜치 붙이기" })).toBeInTheDocument();
    expect(f.getByRole("checkbox", { name: "내 예상 먼저 쓰기" })).toBeChecked();
    expect(f.queryByRole("radio")).toBeNull();
    expect(screen.queryByText("파일·심볼")).toBeNull();
    expect(f.getByRole("button", { name: "묻기" })).toBeDisabled();
  });

  it("자연어만 물으면 질문(·예상)만 보내고 그 질문의 스레드로 간다", async () => {
    const calls = api(MODE_S, { "POST /v1/workspaces/ws1/impact/ask": askReply() });
    renderApp("/impact", <Where />);
    const f = await form();
    fireEvent.change(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" }), { target: { value: QUESTION } });
    fireEvent.change(f.getByLabelText("무엇이 깨질 것 같나요?"), { target: { value: "환불" } });
    fireEvent.click(f.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(where()).toBe("/impact/threads/th1"));
    expect(posts(calls).map((c) => c.body)).toEqual([{ question: QUESTION, prediction: "환불" }]);
  });

  it("브랜치를 붙이면 기준은 저장소의 기본 브랜치로 채워지고, 붙인 대상은 칩(떼기)으로 보이며 diff 로 묻는다", async () => {
    const calls = api(MODE_S, { "POST /v1/workspaces/ws1/impact/ask": askReply("analyzing") });
    renderApp("/impact", <Where />);
    const f = await form();
    const panel = await attachBranch(f);
    await waitFor(() => expect(panel.getByLabelText("기준 브랜치")).toHaveValue("main"));
    expect(panel.getByText("비우면 기본 브랜치 main 와 비교해요")).toBeInTheDocument();
    fireEvent.click(panel.getByRole("button", { name: "붙이기" }));
    const chips = within(f.getByRole("list", { name: "붙인 대상" }));
    expect(chips.getByText("be feature/x ← main")).toBeInTheDocument();
    expect(f.queryByRole("group", { name: "대상 붙이기" })).toBeNull();
    fireEvent.change(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" }), { target: { value: "이 브랜치에서 내가 한 게 어디에 영향이 가?" } });
    fireEvent.click(f.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(where()).toBe("/impact/threads/th1"));
    expect(posts(calls)[0]!.body).toEqual({ question: "이 브랜치에서 내가 한 게 어디에 영향이 가?", attach: { kind: "diff", source: "src1", base: "main", head: "feature/x" } });
  });

  it("저장소가 하나뿐이면 브랜치 붙이기에서 저장소가 미리 골라져 있고 기준도 채워진다", async () => {
    api(MODE_S);
    renderApp("/impact");
    const f = await form();
    fireEvent.click(f.getByRole("button", { name: "브랜치 붙이기" }));
    const panel = within(f.getByRole("region", { name: "브랜치 붙이기" }));
    await waitFor(() => expect(panel.getByLabelText("기준 브랜치")).toHaveValue("main"));
    fireEvent.change(panel.getByLabelText("바꾼 브랜치·커밋"), { target: { value: "feature/x" } });
    expect(panel.getByRole("button", { name: "붙이기" })).toBeEnabled();
  });

  it("기준을 비우면 기준 없이 보내 서버가 기본 브랜치로 비교하고, 기본 브랜치가 없는 저장소는 기준을 쓰라고 안내한다", async () => {
    const calls = api(MODE_S, {
      "GET /v1/workspaces/ws1/impact/branches?source=src1": { branches: ["feature/x", "trunk"], default: "trunk" },
      "POST /v1/workspaces/ws1/impact/ask": askReply("analyzing"),
    });
    renderApp("/impact", <Where />);
    const f = await form();
    const panel = await attachBranch(f);
    await waitFor(() => expect(panel.getByLabelText("기준 브랜치")).toHaveValue("trunk"));
    fireEvent.change(panel.getByLabelText("기준 브랜치"), { target: { value: "" } });
    expect(panel.getByLabelText("기준 브랜치")).toHaveAttribute("placeholder", "trunk");
    fireEvent.click(panel.getByRole("button", { name: "붙이기" }));
    expect(f.getByText("be feature/x ← 기본 브랜치")).toBeInTheDocument();
    fireEvent.change(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" }), { target: { value: "문제 포인트는?" } });
    fireEvent.click(f.getByRole("checkbox", { name: "내 예상 먼저 쓰기" }));
    fireEvent.click(f.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(posts(calls)).toHaveLength(1));
    expect(posts(calls)[0]!.body).toEqual({ question: "문제 포인트는?", attach: { kind: "diff", source: "src1", head: "feature/x" } });
  });

  it("기본 브랜치가 없으면 안내 한 줄", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/branches?source=src1": { branches: ["feature/x"], default: "" } });
    renderApp("/impact");
    const panel = await attachBranch(await form());
    expect(await panel.findByText("이 저장소엔 기본 브랜치(main·master)가 없어요. 기준을 입력하세요")).toBeInTheDocument();
    expect(panel.getByLabelText("기준 브랜치")).toHaveValue("");
  });

  it("PR 을 붙이면 누르자마자 붙고, 떼면 다시 붙이기 버튼", async () => {
    const calls = api(MODE_S, { "POST /v1/workspaces/ws1/impact/ask": askReply("analyzing") });
    renderApp("/impact", <Where />);
    const f = await form();
    fireEvent.click(f.getByRole("button", { name: "PR 붙이기" }));
    fireEvent.click(await f.findByRole("button", { name: /환불 기간 늘리기/ }));
    expect(f.getByText("PR #12 환불 기간 늘리기")).toBeInTheDocument();
    fireEvent.click(f.getByRole("button", { name: "PR #12 환불 기간 늘리기 떼기" }));
    expect(f.getByRole("button", { name: "PR 붙이기" })).toBeInTheDocument();
    fireEvent.click(f.getByRole("button", { name: "PR 붙이기" }));
    fireEvent.click(await f.findByRole("button", { name: /환불 기간 늘리기/ }));
    fireEvent.change(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" }), { target: { value: "이 PR 위험한 곳?" } });
    fireEvent.click(f.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(where()).toBe("/impact/threads/th1"));
    expect(posts(calls)[0]!.body).toEqual({ question: "이 PR 위험한 곳?", attach: { kind: "pr", pr: 12, source: "shop/be" } });
  });

  it("최근 질문: 제목은 첫 질문, 상태·시각, 누르면 스레드 — 돌아오면 다시 읽어 '답하는 중'으로 남지 않는다", async () => {
    let last: AskTurn["state"] = "answering";
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads?limit=20": () => ({ body: { threads: [{ ...thread([ANSWERED]), turns: undefined, lastState: last }] } }) });
    renderApp("/impact", <Where />, createQueryClient());
    const recent = within(await screen.findByRole("list", { name: "최근 질문" }));
    const link = await recent.findByRole("link", { name: new RegExp(QUESTION) });
    expect(link).toHaveAttribute("href", "/impact/threads/th1");
    expect(link).toHaveTextContent("답하는 중");
    last = "done";
    fireEvent.click(link);
    await waitFor(() => expect(where()).toBe("/impact/threads/th1"));
    const back = await waitFor(() => {
      const el = document.querySelector<HTMLAnchorElement>(".fg-page__back");
      expect(el).not.toBeNull();
      return el!;
    });
    fireEvent.click(back);
    await waitFor(() => expect(where()).toBe("/impact"));
    const again = within(await screen.findByRole("list", { name: "최근 질문" }));
    await waitFor(() => expect(again.getByRole("link", { name: new RegExp(QUESTION) })).toHaveTextContent("답함"));
  });

  it("최근 질문: 문서만 바꾼 브랜치를 물은 스레드는 '코드 변경 없음'", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads?limit=20": { threads: [{ ...thread([ANSWERED]), turns: undefined, lastState: "done", lastStatus: "no_code" }] } });
    renderApp("/impact", <Where />);
    const recent = within(await screen.findByRole("list", { name: "최근 질문" }));
    const link = await recent.findByRole("link", { name: new RegExp(QUESTION) });
    expect(link).toHaveTextContent("코드 변경 없음");
    expect(link).not.toHaveTextContent("답함");
  });

  it("최근 질문: 바뀐 코드가 지도에 없는 브랜치는 '지도에 없는 코드 변경'", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads?limit=20": { threads: [{ ...thread([ANSWERED]), turns: undefined, lastState: "done", lastStatus: "unread" }] } });
    renderApp("/impact", <Where />);
    const recent = within(await screen.findByRole("list", { name: "최근 질문" }));
    const link = await recent.findByRole("link", { name: new RegExp(QUESTION) });
    expect(link).toHaveTextContent("지도에 없는 코드 변경");
    expect(link).not.toHaveTextContent("답함");
  });

  it("붙인 대상은 묻고 스레드에 갔다 돌아와도 남고, 떼면 다음에도 없다", async () => {
    api(MODE_S, { "POST /v1/workspaces/ws1/impact/ask": askReply("analyzing") });
    const { unmount } = renderApp("/impact", <Where />);
    let f = await form();
    const panel = await attachBranch(f);
    await waitFor(() => expect(panel.getByLabelText("기준 브랜치")).toHaveValue("main"));
    fireEvent.click(panel.getByRole("button", { name: "붙이기" }));
    fireEvent.change(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" }), { target: { value: "어디가 깨져?" } });
    fireEvent.click(f.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(where()).toBe("/impact/threads/th1"));
    unmount();

    const again = renderApp("/impact", <Where />);
    f = await form();
    const chips = within(f.getByRole("list", { name: "붙인 대상" }));
    expect(chips.getByText("be feature/x ← main")).toBeInTheDocument();
    fireEvent.click(chips.getByRole("button", { name: "be feature/x ← main 떼기" }));
    expect(f.getByRole("group", { name: "대상 붙이기" })).toBeInTheDocument();
    again.unmount();

    renderApp("/impact", <Where />);
    f = await form();
    expect(f.queryByRole("list", { name: "붙인 대상" })).toBeNull();
  });

  it("옛 주소 /impact?run= 은 결과 주소로 넘긴다", async () => {
    api(MODE_S);
    renderApp("/impact?run=run9", <Where />);
    await waitFor(() => expect(where()).toBe("/impact/runs/run9"));
  });
});

describe("변경 영향 스레드 /impact/threads/:id", () => {
  it("맨 위 줄(찾은 대상 · 본 코드)의 칸 수는 창 폭이 아니라 그 줄의 실제 폭으로 — 좁은 본문(셸 안 390)은 한 칸, 넓으면 두 칸", async () => {
    const at = (w: number) => vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: w, height: 0, x: 0, y: 0, top: 0, left: 0, right: w, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const top = async () => (await screen.findByRole("list", { name: "질문에서 찾은 대상" }, { timeout: 4000 })).closest("[data-cols]")!;
    // 창(jsdom 1024)은 넓어도 줄이 좁으면 한 칸
    let rect = at(340);
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([ANSWERED]) });
    const narrow = renderApp("/impact/threads/th1");
    expect(await top()).toHaveAttribute("data-cols", "1");
    expect((await top()).className).toContain("grid-cols-1");
    narrow.unmount();
    rect.mockRestore();
    rect = at(700);
    renderApp("/impact/threads/th1");
    expect(await top()).toHaveAttribute("data-cols", "2");
    expect((await top()).className).toContain("grid-cols-2");
    rect.mockRestore();
  });

  it("AI 가 답을 쓰지 못한 차례(요청이 몰림)·실패한 차례는 서버 문구 + [다시 시도] — 누르면 그 차례를 다시 돌리고 답이 나온다", async () => {
    const BUSY = "AI 요청이 몰려 답을 쓰지 못했어요. 잠시 뒤 다시 시도해 주세요.";
    let turn: AskTurn = { ...ANSWERED, answer: { status: "error", message: BUSY, items: [], evidence: [], removed: [] } };
    const calls = api(MODE_S, {
      "GET /v1/workspaces/ws1/impact/threads/th1": () => ({ body: thread([turn]) }),
      "POST /v1/workspaces/ws1/impact/turns/tu1/retry": () => {
        turn = { ...ANSWERED, answer: undefined, state: "answering", createdAt: "2026-12-09T09:05:00Z" };
        return { status: 202, body: { turn } };
      },
    });
    renderApp("/impact/threads/th1");
    const retry = await screen.findByRole("button", { name: "다시 시도" });
    expect(screen.getByRole("alert")).toHaveTextContent(`답을 만들지 못했어요.${BUSY}`);
    expect(screen.queryByText(/HTTP|queue_full/)).toBeNull();
    fireEvent.click(retry);
    await waitFor(() => expect(posts(calls).map((c) => c.url)).toEqual(["/v1/workspaces/ws1/impact/turns/tu1/retry"]));
    expect(await screen.findByRole("status", { name: t("today.progress") })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "다시 시도" })).toBeNull();
    turn = ANSWERED;
    expect(await screen.findByText("환불 생성이 주문 생성을 부른다.", {}, { timeout: 4000 })).toBeInTheDocument();
    expect(screen.queryByText(BUSY)).toBeNull();
  });

  it("가운데 차례 [다시 시도]: 누르자마자 그 단추는 로딩·잠김, 다른 실패 차례 단추도 잠김 — 받은 차례는 제자리(가운데)에서 진행", async () => {
    const BUSY = "AI 요청이 몰려 답을 쓰지 못했어요. 잠시 뒤 다시 시도해 주세요.";
    const failed = (id: string, at: string): AskTurn => ({ ...ANSWERED, id, question: `${QUESTION} ${id}`, createdAt: at, answer: { status: "error", message: BUSY, items: [], evidence: [], removed: [] } });
    let turns: AskTurn[] = [ANSWERED, failed("tu2", "2026-12-09T09:01:00Z"), failed("tu3", "2026-12-09T09:02:00Z")];
    api(MODE_S, {
      "GET /v1/workspaces/ws1/impact/threads/th1": () => ({ body: thread(turns) }),
      "POST /v1/workspaces/ws1/impact/turns/tu2/retry": () => {
        turns = [turns[0]!, { ...turns[1]!, answer: undefined, state: "answering", startedAt: "2026-12-09T09:10:00Z" }, turns[2]!];
        return { status: 202, body: { turn: turns[1] } };
      },
    });
    // 서버 답을 붙잡아 두어 보내는 중의 단추를 본다
    const mocked = globalThis.fetch;
    let release = () => {};
    const gate = new Promise<void>((resolve) => { release = resolve; });
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (String(input).endsWith("/tu2/retry")) { await gate; }
      return mocked(input, init);
    }));
    renderApp("/impact/threads/th1");
    const list = await screen.findByRole("list", { name: t("impact.thread.turns") });
    await waitFor(() => expect(within(list).getAllByRole("button", { name: "다시 시도" })).toHaveLength(2));
    const [second, third] = within(list).getAllByRole("button", { name: "다시 시도" });
    fireEvent.click(second!);
    await waitFor(() => expect(second).toHaveAttribute("aria-busy", "true"));
    expect(second).toBeDisabled();
    expect(third).toBeDisabled();
    expect(third).not.toHaveAttribute("aria-busy");
    release();
    const items = () => within(list).getAllByRole("listitem").filter((li) => li.parentElement === list);
    await waitFor(() => expect(within(items()[1]!).getByRole("status", { name: t("today.progress") })).toBeInTheDocument());
    expect(items()).toHaveLength(3);
    expect(within(items()[2]!).getByRole("button", { name: "다시 시도" })).toBeDisabled();
    expect(within(items()[0]!).queryByRole("status", { name: t("today.progress") })).toBeNull();
  });

  it("다른 창이 먼저 그 차례를 다시 돌렸으면(409) 안내하고 대화를 다시 읽어 진행을 보인다", async () => {
    const HELD = "아직 답을 쓰는 중이거나 이미 답이 나온 질문이에요.";
    let turn: AskTurn = { ...ANSWERED, answer: undefined, state: "failed", error: "문제가 생겨 답을 끝내지 못했어요." };
    api(MODE_S, {
      "GET /v1/workspaces/ws1/impact/threads/th1": () => ({ body: thread([turn]) }),
      "POST /v1/workspaces/ws1/impact/turns/tu1/retry": () => {
        turn = { ...ANSWERED, answer: undefined, state: "answering" };
        return { status: 409, body: { error: { code: "CONFLICT", message: HELD } } };
      },
    });
    renderApp("/impact/threads/th1");
    fireEvent.click(await screen.findByRole("button", { name: "다시 시도" }));
    expect(await screen.findByText(HELD)).toBeInTheDocument();
    expect(await screen.findByRole("status", { name: t("today.progress") })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "다시 시도" })).toBeNull();
  });

  it("실패한 차례(state failed)도 오류 문구 + [다시 시도]", async () => {
    const calls = api(MODE_S, {
      "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: undefined, state: "failed", error: "문제가 생겨 답을 끝내지 못했어요." }]),
      "POST /v1/workspaces/ws1/impact/turns/tu1/retry": { status: 202, body: { turn: { ...ANSWERED, answer: undefined, state: "answering" } } },
    });
    renderApp("/impact/threads/th1");
    fireEvent.click(await screen.findByRole("button", { name: "다시 시도" }));
    expect(screen.getByText("문제가 생겨 답을 끝내지 못했어요.")).toBeInTheDocument();
    await waitFor(() => expect(posts(calls)).toHaveLength(1));
  });

  it("찾기 → 분석 → 답: 진행을 보이다가 찾은 대상(업무 이름 먼저) · 이 변경이 닿는 기능 · 섹션별 답과 근거 번호 · 전체 결과", async () => {
    let turn: AskTurn = { ...ANSWERED, targets: [], found: false, runId: undefined, answer: undefined, state: "finding" };
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": () => ({ body: thread([turn]) }) });
    renderApp("/impact/threads/th1", <Where />);
    expect(await screen.findByRole("heading", { level: 1, name: QUESTION })).toBeInTheDocument();
    const steps = await screen.findByRole("status", { name: t("today.progress") });
    expect(within(steps).getAllByRole("listitem").filter((li) => li.textContent !== "→").map((li) => li.textContent)).toEqual(["대상 찾기", "영향 분석", "답 쓰기"]);
    expect(within(steps).getByText("대상 찾기")).toHaveAttribute("aria-current", "step");

    turn = ANSWERED;
    const found = within(await screen.findByRole("list", { name: "질문에서 찾은 대상" }, { timeout: 4000 }));
    const rows = found.getAllByRole("listitem");
    expect(rows[0]).toHaveTextContent("주문");
    expect(rows[0]!.firstElementChild?.firstElementChild).toHaveTextContent(/^주문$/);
    expect(rows[0]).toHaveTextContent("be:src/routes/orders.ts#create");
    expect(rows[1]).toHaveTextContent("be:src/util/money.ts");
    expect(screen.getByText("내 예상: 환불")).toBeInTheDocument();

    // 답이 먼저, 그 아래 이 변경이 닿는 기능
    const featuresRegion = await screen.findByRole("region", { name: "이 변경이 닿는 기능" });
    expect(screen.getByRole("region", { name: "답" }).compareDocumentPosition(featuresRegion) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const answer = within(screen.getByRole("region", { name: "답" }));
    expect(answer.getAllByRole("heading").map((h) => h.textContent).slice(0, 2)).toEqual(["먼저 정할 것", "영향받는 곳"]);
    expect(within(answer.getByRole("list", { name: "먼저 정할 것" })).getByRole("listitem")).toHaveTextContent("환불 사유도 취소 사유처럼 따로 저장할지 정해야 한다.근거 1");
    expect(answer.getByRole("heading", { name: "영향받는 곳" })).toBeInTheDocument();
    expect(answer.getByRole("heading", { name: "주의할 점" })).toBeInTheDocument();
    expect(answer.getByRole("heading", { name: "확인할 테스트" })).toBeInTheDocument();
    expect(answer.queryByRole("heading", { name: "물어볼 사람" })).toBeNull();
    expect(within(answer.getByRole("list", { name: "주의할 점" })).getByRole("listitem")).toHaveTextContent("환불 사유가 비면 환불 생성이 실패할 수 있다.근거 2");
    // 근거 목록은 접혀 있다 — 펼치면 줄마다 짧은 이름 먼저, 전체 경로는 그 뒤
    expect(answer.queryByRole("list", { name: "근거" })).toBeNull();
    fireEvent.click(answer.getByRole("button", { name: /^근거 ?\d+$/ }));
    const ev = within(answer.getByRole("list", { name: "근거" })).getAllByRole("listitem");
    expect(ev).toHaveLength(2);
    expect(ev[0]!.children[1]).toHaveTextContent(/^create$/);
    expect(ev[0]).toHaveTextContent("be/src/routes/refunds.ts#create");
    expect(answer.getByText("근거가 맞지 않아 뺀 문장 1개")).toBeInTheDocument();
    // 문장 끝 '근거 N' 을 누르면 근거 목록이 펼쳐진 채 그 문장의 근거만 칠해진다
    fireEvent.click(answer.getByRole("button", { name: /^근거 ?\d+$/ }));
    expect(answer.queryByRole("list", { name: "근거" })).toBeNull();
    fireEvent.click(answer.getByRole("button", { name: "근거 1, 2 보기" }));
    const lit = within(answer.getByRole("list", { name: "근거" })).getAllByRole("listitem");
    expect(lit.map((li) => li.className.includes("bg-accent-subtle"))).toEqual([true, true]);
    fireEvent.click(answer.getByRole("button", { name: "근거 2 보기" }));
    expect(within(answer.getByRole("list", { name: "근거" })).getAllByRole("listitem").map((li) => li.className.includes("bg-accent-subtle"))).toEqual([false, true]);

    // 전체 결과는 질문에서 열고, ← 는 그 질문으로
    fireEvent.click(screen.getByRole("link", { name: "전체 결과 보기" }));
    await waitFor(() => expect(where()).toBe("/impact/runs/run9?thread=th1"));
    await waitFor(() => expect(document.querySelector(".fg-page__back")).toHaveAttribute("href", "/impact/threads/th1"));
  });

  it("줄기·가지 흐름: 확인할 문제·얘기할 사람 → 정거장(화면 → 서버) 아래 영역 카드 → 호출로 안 닿는 곳, 줄을 누르면 그 자리에서 원문·근거, 테스트는 아래 한 줄", async () => {
    const items: AnswerSentence[] = [
      { section: "summary", text: "주문 화면과 정산 리포트가 닿습니다. 사유 저장 방식을 먼저 정해야 합니다.", grade: "code", refs: [1] },
      { section: "summary", text: "만들기 전에 사유 저장 방식을 정해야 합니다.", grade: "code", refs: [1] },
      { section: "decide", area: "주문 화면", headline: "사유를 따로 저장할까?", text: "환불 사유를 취소 사유처럼 따로 저장할지 정해야 한다.", grade: "code", refs: [1] },
      { section: "impact", area: "주문 화면", headline: "환불 버튼이 사유를 보냄", text: "주문 화면의 환불 버튼이 `createRefund` 로 사유를 보낸다.", grade: "code", refs: [1] },
      { section: "risk", area: "정산 리포트", headline: "옛 환불은 빈 사유", text: "사유 없는 옛 환불은 리포트에서 빈 값이다.", grade: "inferred", refs: [2] },
      { section: "impact", area: "알림 문구", headline: "알림 문구 목록", text: "알림 문구가 환불 사유 이름을 따로 가진다.", grade: "inferred", refs: [2] },
      { section: "risk", area: "알림 문구", headline: "문구에 새 사유 없음", text: "알림 문구에 새 환불 사유가 없다.", grade: "code", refs: [2] },
      { section: "test", area: "정산 리포트", headline: "리포트 테스트 없음", text: "정산 리포트 합계를 보는 테스트가 없다.", grade: "inferred", refs: [2] },
      { section: "people", headline: "A 에게", text: "A 에게 물어보면 된다.", grade: "inferred", refs: [2] },
    ];
    const flow = {
      stations: [{ layer: "ui" as const, names: ["createRefund"] }, { layer: "srv" as const, names: ["refunds.ts"] }],
      areas: [
        { name: "주문 화면", station: "ui" as const, kind: "code" as const, start: true, layer: "ui" as const },
        { name: "정산 리포트", station: "srv" as const, kind: "table" as const, layer: "data" as const, links: [{ from: "주문 화면", kind: "code" as const, n: 1 }] },
        { name: "알림 문구", layer: "srv" as const },
      ],
    };
    const owners = {
      byItem: items.map((x) => (x.section === "decide" ? [{ identityId: "a", displayName: "Alice" }]
        : x.area === "정산 리포트" && x.section === "risk" ? [{ identityId: "b", displayName: "Bob" }, { identityId: "c", displayName: "Carol" }] : [])),
      people: [{ identityId: "a", displayName: "Alice", areas: ["주문 화면"], items: 1 }, { identityId: "b", displayName: "Bob", areas: ["정산 리포트"], items: 1 }],
    };
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: { ...ANSWERED.answer!, items }, flow, owners }]) });
    renderApp("/impact/threads/th1");
    const region = await screen.findByRole("region", { name: "번지는 흐름" });
    // 옛 구역 목록·영향 지도는 없다(중복 없이 흐름 하나)
    expect(screen.queryByRole("region", { name: "답" })).toBeNull();
    expect(screen.queryByRole("region", { name: "영향 지도" })).toBeNull();
    // 짧은 답은 첫 문장만(정할 것은 결정 띠가 보인다), 흐름 위
    const lead = screen.getByRole("region", { name: "짧은 답" });
    // 결론은 칸 머리 없는 요약 띠(강조 면 + 왼쪽 강조 선)
    expect(lead).toHaveTextContent(/^주문 화면과 정산 리포트가 닿습니다\.$/);
    // 강조색은 「고른 것」 표시 — 결론 띠는 굵은 왼쪽 본문색 선 + 띄운 면
    expect(lead.className).toContain("border-l-4 border-l-fg bg-canvas-elevated");
    expect(lead.className).not.toMatch(/accent/);
    expect(lead.compareDocumentPosition(region) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const flowView = within(region);
    expect(flowView.getAllByRole("heading").map((h) => h.textContent)).toEqual(["확인할 문제3", "정할 것 1", "확인된 위험 1", "추정 위험 1", "얘기할 사람", "그림으로 보기", "1. 화면", "2. 서버", "호출로 안 닿는 곳 1", "확인할 테스트"]);
    // 덩어리마다 리포트 칸(테두리 + 면 + 칸 머리), 영향받는 곳 목록이 없는 옛 답이라 그림 칸은 펼친 채
    for (const name of ["확인할 문제", "얘기할 사람", "그림으로 보기"]) {
      expect(flowView.getByRole("region", { name }).className).toContain("border-line bg-canvas-elevated");
    }
    expect(flowView.getByRole("button", { name: "그림으로 보기" })).toHaveAttribute("aria-expanded", "true");
    // 확인할 문제: 정할 것 → 위험, 한 줄에 종류 · 요약 · 어디(층 · 영역) · 등급·근거 · 담당자. 옛 결정 띠는 없다
    const problems = within(flowView.getByRole("region", { name: "확인할 문제" })).getAllByRole("button");
    expect(problems.map((b) => b.textContent)).toEqual([
      "사유를 따로 저장할까?Alice화면 · 주문 화면●확인 · 근거 1환불 사유를 취소 사유처럼 따로 저장할지 정해야 한다.",
      "문구에 새 사유 없음호출로 안 닿는 곳 · 서버 · 알림 문구근거 1알림 문구에 새 환불 사유가 없다.",
      "옛 환불은 빈 사유Bob 외 1서버 · 정산 리포트근거 1사유 없는 옛 환불은 리포트에서 빈 값이다.",
    ]);
    // 담당자는 첫 사람 + 외 n(글자 중간에서 자르지 않음), 전체는 그 칸과 줄 버튼의 title 에
    const many = within(problems[2]!).getByText("Bob 외 1");
    expect(many).toHaveAttribute("title", "Bob, Carol");
    expect(many.className).not.toContain("truncate");
    expect(problems[2]).toHaveAttribute("title", "사유 없는 옛 환불은 리포트에서 빈 값이다.\nBob, Carol");
    expect(problems[1]).toHaveAttribute("title", "알림 문구에 새 환불 사유가 없다.");
    // 층 칩: 정거장 열 안의 카드에는 없고(열 제목이 층), 호출로 안 닿는 곳의 카드에만 — 목록의 「어디」와 같은 낱말
    expect(region.querySelector('[data-area="주문 화면"] [data-layer]')).toBeNull();
    expect(region.querySelector('[data-area="정산 리포트"] [data-layer]')).toBeNull();
    expect(region.querySelector('[data-area="알림 문구"] [data-layer]')).toHaveTextContent("서버");
    // 「어디」·사람의 영역은 카드가 걸린 정거장 이름(정산 리포트는 근거 층이 데이터여도 서버 정거장에 걸렸으니 서버)
    const people = within(flowView.getByRole("list", { name: "얘기할 사람" })).getAllByRole("button");
    expect(people.map((b) => b.textContent)).toEqual(["Alice화면 · 주문 화면문제 1건", "Bob서버 · 정산 리포트문제 1건"]);
    // 사람을 누르면 그 사람의 문제 줄만 표시, 다시 누르면 풂
    const rowsLi = () => within(flowView.getByRole("region", { name: "확인할 문제" })).getAllByRole("listitem");
    fireEvent.click(people[1]!);
    expect(people[1]).toHaveAttribute("aria-pressed", "true");
    expect(rowsLi().map((li) => li.hasAttribute("data-mine"))).toEqual([false, false, true]);
    expect(within(rowsLi()[2]!).getByRole("button").className).toContain("border-accent");
    expect(rowsLi()[0]!.className).toContain("opacity-50");
    fireEvent.click(people[1]!);
    expect(people[1]).toHaveAttribute("aria-pressed", "false");
    expect(rowsLi().some((li) => li.hasAttribute("data-mine") || li.className.includes("opacity-50"))).toBe(false);
    // 맨 아래 AI 의 사람 문장 줄은 없다(사람은 위 목록)
    expect(flowView.queryByRole("button", { name: /A 에게/ })).toBeNull();
    // 문제 줄을 누르면 그 줄 바로 아래에 원문·근거(굴리지 않는다), 그림의 그 카드 줄도 펴고 강조한다. 다시 누르면 접는다
    const inCard = within(region.querySelector('[data-area="주문 화면"]') as HTMLElement).getByRole("button", { name: /사유를 따로 저장할까\?/ });
    expect(inCard).toHaveTextContent("정할 것사유를 따로 저장할까?");
    expect(inCard.closest("li")!.className).not.toContain("bg-accent-subtle");
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView").mockImplementation(() => {});
    expect(problems[0]).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(problems[0]!);
    expect(problems[0]).toHaveAttribute("aria-current", "true");
    expect(problems[0]).toHaveAttribute("aria-expanded", "true");
    expect(problems[0]!.closest("li")).toHaveTextContent("환불 사유를 취소 사유처럼 따로 저장할지 정해야 한다.");
    expect(scroll).not.toHaveBeenCalled();
    scroll.mockRestore();
    expect(inCard).toHaveAttribute("aria-expanded", "true");
    expect(inCard.closest("li")!.className).toContain("bg-accent-subtle");
    fireEvent.click(problems[0]!);
    expect(problems[0]).toHaveAttribute("aria-expanded", "false");
    expect(problems[0]!.closest("li")!.children).toHaveLength(1);
    // 카드: 바꾸는 곳 표시, 줄은 요약 + 확인/추정 · 근거 수, 원문은 펼치기 전엔 없다
    const order = region.querySelector('[data-area="주문 화면"]') as HTMLElement;
    expect(order).toHaveTextContent("바꾸는 곳");
    const line = within(order).getByRole("button", { name: /환불 버튼이 사유를 보냄/ });
    expect(line).toHaveTextContent("고칠 곳환불 버튼이 사유를 보냄 ●확인 · 근거 1");
    expect(line.className).toContain("min-h-touch");
    expect(region).not.toHaveTextContent("로 사유를 보낸다");
    fireEvent.click(line);
    expect(line).toHaveAttribute("aria-expanded", "true");
    expect(order.querySelector("code")).toHaveTextContent("createRefund");
    // 근거 줄은 번호 · 짧은 이름, 그 아래 전체 경로를 자르지 않고 / 뒤에서만 줄을 바꾼다
    const ref = within(line.closest("li")!).getAllByRole("listitem").find((li) => li.textContent?.startsWith("[1]"))!;
    expect(ref).toHaveTextContent("[1]createbe/src/routes/refunds.ts#create");
    expect(ref.querySelectorAll("wbr").length).toBeGreaterThan(0);
    expect(ref.innerHTML).not.toContain("truncate");
    expect(ref.innerHTML).not.toContain("break-all");
    // 가지가 나온 카드와 호출로 안 닿는 카드(점선)
    const report = region.querySelector('[data-area="정산 리포트"]') as HTMLElement;
    expect(within(report).getByRole("button", { name: /옛 환불은 빈 사유/ })).toHaveTextContent("위험옛 환불은 빈 사유 ○추정 · 근거 1");
    expect(report).toHaveTextContent("주문 화면에서 이어짐");
    expect(region.querySelector('[data-area="알림 문구"]')!.className).toContain("border-dashed");
    // 테스트·물어볼 사람은 카드 밖 아래 한 줄
    expect(report).not.toHaveTextContent("리포트 테스트 없음");
    // 흐름 답 차례는 바깥 상자(테두리·바탕)가 없다 — 상자는 정거장·카드 두 겹
    expect(region.closest("li")!.className).not.toContain("bg-canvas-elevated");
    // 테스트 줄: 제목은 따로 열, 항목은 옆 틀(둘째 줄도 같은 x)
    const testTitle = flowView.getByRole("heading", { name: "확인할 테스트" });
    expect(testTitle.className).toContain("shrink-0");
    expect(testTitle.nextElementSibling!.className).toContain("flex-wrap");
    fireEvent.click(flowView.getByRole("button", { name: "정산 리포트 리포트 테스트 없음" }));
    expect(region).toHaveTextContent("정산 리포트 합계를 보는 테스트가 없다.");
  });

  it("요약 칸이 없고 흐름도 없는 옛 답(영역 이름은 있음): 카드 줄은 원문 앞부분, 정거장 없이 카드만", async () => {
    const items: AnswerSentence[] = [
      { section: "impact", area: "주문 화면", text: "주문 화면이 `createRefund` 를 불러 환불 사유를 함께 보내고 그 값을 그대로 저장한다.", grade: "code", refs: [1] },
    ];
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: { ...ANSWERED.answer!, items } }]) });
    renderApp("/impact/threads/th1");
    const region = within(await screen.findByRole("region", { name: "번지는 흐름" }));
    expect(region.queryByRole("heading", { name: /화면$/ })).toBeNull();
    // 글자 수로 자르지 않고 원문 그대로 — 두 줄 넘침은 화면 폭(line-clamp-2)이 자른다
    const line = region.getByRole("button", { name: /주문 화면이 createRefund 를 불러 환불 사유를 함께 보내고 그 값을 그대로 저장한다\./ });
    expect(line.innerHTML).toContain("line-clamp-2");
  });

  it("담당자 계산이 없는 옛 스레드(실행이 지워짐): 문제는 전부 보이고 담당자 칸은 비며, 얘기할 사람은 AI 가 쓴 사람 문장", async () => {
    const items: AnswerSentence[] = [
      { section: "risk", area: "정산 리포트", text: "옛 환불은 리포트에서 빈 값이다.", grade: "inferred", refs: [1] },
      { section: "decide", area: "주문 화면", text: "사유를 따로 저장할지 정해야 한다.", grade: "code", refs: [1] },
      { section: "risk", area: "주문 화면", text: "취소 화면이 사유를 비워 보낸다.", grade: "code", refs: [1] },
      { section: "people", text: "A 에게 물어보면 된다.", grade: "inferred", refs: [1] },
    ];
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: { ...ANSWERED.answer!, items } }]) });
    renderApp("/impact/threads/th1");
    const region = within(await screen.findByRole("region", { name: "번지는 흐름" }));
    expect(within(region.getByRole("region", { name: "확인할 문제" })).getAllByRole("button").map((b) => b.textContent)).toEqual([
      "사유를 따로 저장할지 정해야 한다.주문 화면●확인 · 근거 1",
      "취소 화면이 사유를 비워 보낸다.주문 화면근거 1",
      "옛 환불은 리포트에서 빈 값이다.정산 리포트근거 1",
    ]);
    expect(region.getByRole("region", { name: "얘기할 사람" })).toHaveTextContent("A 에게 물어보면 된다.");
  });

  it("영역 이름이 없는 옛 답은 구역 목록(흐름 없음)", async () => {
    api(MODE_S);
    renderApp("/impact/threads/th1");
    await screen.findByRole("region", { name: "답" });
    expect(screen.queryByRole("region", { name: "번지는 흐름" })).toBeNull();
  });

  it("✕ 로 대상을 빼면 같은 질문을 남은 대상으로 다시 묻는다(대상이 하나뿐이면 ✕ 가 없다)", async () => {
    const calls = api(MODE_S, { "POST /v1/workspaces/ws1/impact/ask": askReply("analyzing") });
    renderApp("/impact/threads/th1");
    const found = within(await screen.findByRole("list", { name: "질문에서 찾은 대상" }));
    expect(found.queryByRole("button", { name: "주문 create 빼고 다시 분석" })).toBeInTheDocument();
    fireEvent.click(found.getByRole("button", { name: "be:src/util/money.ts 빼고 다시 분석" }));
    await waitFor(() => expect(posts(calls)).toHaveLength(1));
    expect(posts(calls)[0]!.body).toEqual({ threadId: "th1", question: QUESTION, prediction: "환불", targets: [TARGETS[0]] });
  });

  it("대상이 하나뿐이거나 붙인 대상이면 ✕ 가 없다", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, targets: [TARGETS[0]!] }, { ...ANSWERED, id: "tu2", targets: [], found: false, attach: RUN.input, attachLabel: "be develop…feature/x" }]) });
    renderApp("/impact/threads/th1");
    expect(await screen.findByText("붙인 대상: be develop…feature/x")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /빼고 다시 분석/ })).toBeNull();
  });

  it("이어 묻기는 같은 스레드에 질문만 보낸다(같은 분석을 쓰는 차례는 기능 구역을 되풀이하지 않는다)", async () => {
    const calls = api(MODE_S, {
      "GET /v1/workspaces/ws1/impact/threads/th1": thread([ANSWERED, { ...ANSWERED, id: "tu2", question: "결제 쪽은 빼고", targets: TARGETS }]),
      "POST /v1/workspaces/ws1/impact/ask": askReply("answering"),
    });
    renderApp("/impact/threads/th1");
    await screen.findByText("결제 쪽은 빼고");
    await waitFor(() => expect(screen.getAllByRole("region", { name: "이 변경이 닿는 기능" })).toHaveLength(1));
    // 마지막 차례가 아니면 ✕ 가 없다
    expect(screen.getAllByRole("button", { name: /빼고 다시 분석/ })).toHaveLength(2);
    const follow = within(screen.getByRole("form", { name: "이어 묻기" }));
    fireEvent.change(follow.getByRole("textbox", { name: "이어 묻기" }), { target: { value: "이 부분 더 자세히" } });
    fireEvent.click(follow.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(posts(calls)).toHaveLength(1));
    expect(posts(calls)[0]!.body).toEqual({ threadId: "th1", question: "이 부분 더 자세히" });
    await waitFor(() => expect(follow.getByRole("textbox", { name: "이어 묻기" })).toHaveValue(""));
  });

  it("AI 를 못 쓰면 찾은 대상·영향 분석과 분석 요점(영향 곳·테스트 없는 곳·물어볼 사람·걸린 규칙), 답 자리에 실제 이유와 그 설정으로 가는 링크", async () => {
    const reason = "AI 작업 '영향 설명'이 꺼져 있어 대상과 영향 분석만 보여 줘요.";
    const withPeople = { ...RUN, graph: { ...RUN.graph!, askPeople: [{ identityId: "p1", displayName: "김하나", share: 0.6, files: 2, window: "90d" }] } };
    api(MODE_S, {
      "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: { status: "disabled", reason: "point_off", message: reason, items: [], evidence: [], removed: [] } }]),
      "GET /v1/workspaces/ws1/impact/runs/run9": withPeople,
    });
    renderApp("/impact/threads/th1");
    expect(await screen.findByText(reason)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "설정에서 바꾸기" })).toHaveAttribute("href", "/settings/ai#ai-points");
    expect(screen.getByRole("list", { name: "질문에서 찾은 대상" })).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "이 변경이 닿는 기능" })).toBeInTheDocument();
    const gist = within(await screen.findByRole("region", { name: "분석 요점" }));
    expect(gist.getByText("영향 2곳")).toBeInTheDocument();
    expect(gist.getByText("create, money.ts")).toBeInTheDocument();
    expect(gist.getByText("테스트 없는 곳 1")).toBeInTheDocument();
    expect(gist.getByText("김하나")).toBeInTheDocument();
    expect(gist.getByText("주문 금액은 0 보다 커야 한다, 환불은 7일 안에만")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "전체 결과 보기" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "답" })).toBeNull();
  });

  it.each([
    ["no_provider", "/settings/ai#ai-provider"],
    ["env_off", "/settings/ai#ai-provider"],
    ["no_consent", "/settings/ai#ai-consent"],
    ["budget", "/settings/ai#ai-limits"],
  ] as const)("AI 를 못 쓴 이유 %s 는 %s 로 잇는다", async (why, href) => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: { status: why === "no_consent" ? "consent_required" : why === "budget" ? "budget" : "disabled", reason: why, message: "이유", items: [], evidence: [], removed: [] } }]) });
    renderApp("/impact/threads/th1");
    expect(await screen.findByRole("link", { name: "설정에서 바꾸기" })).toHaveAttribute("href", href);
  });

  it("뺀 대상이 있는 차례: ✕ 로 같은 질문을 다시 물었으면 제목이 '… 빼고 다시 분석', 이어 묻기면 질문 아래 한 줄", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([
      ANSWERED,
      { ...ANSWERED, id: "tu2", runId: "run9", targets: [TARGETS[0]!], leftOut: ["be:src/util/money.ts"] },
      { ...ANSWERED, id: "tu3", question: "주문 쪽은 빼고 알려 줘", targets: [TARGETS[0]!], leftOut: ["주문"] },
    ]) });
    renderApp("/impact/threads/th1");
    const turns = within(await screen.findByRole("list", { name: "질문과 답" }));
    expect(await turns.findByText("be:src/util/money.ts 빼고 다시 분석")).toBeInTheDocument();
    // 첫 차례의 질문은 화면 제목과 같아 차례 안에서는 되풀이하지 않는다
    expect(turns.queryAllByText(QUESTION)).toHaveLength(0);
    expect(turns.getByText("주문 쪽은 빼고 알려 줘")).toBeInTheDocument();
    expect(turns.getByText("주문 빼고 다시 분석")).toBeInTheDocument();
  });

  it("질문에서 아무것도 못 찾으면 이유만(분석·결과 링크 없음), 실패한 차례는 이유", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([
      { ...ANSWERED, targets: [], runId: undefined, answer: { status: "no_target", message: "질문에서 읽은 기능·코드를 찾지 못했어요.", items: [], evidence: [], removed: [] } },
      { ...ANSWERED, id: "tu2", state: "failed", answer: undefined, error: "끝나기 전에 멈췄어요(앱이 닫혔어요). 다시 물어 주세요." },
    ]) });
    renderApp("/impact/threads/th1");
    expect(await screen.findByText("질문에서 읽은 기능·코드를 찾지 못했어요.")).toBeInTheDocument();
    expect(screen.getByRole("alert")).toHaveTextContent("끝나기 전에 멈췄어요");
  });
});

describe("변경 영향 — Witems 사본", () => {
  it("대상 없는 질문은 사본에 바로 묻는다(맥 요청 없음)", async () => {
    const calls = api(MODE_W, { "POST /v1/workspaces/ws1/impact/ask": askReply() });
    renderApp("/impact", <Where />);
    const f = await form();
    fireEvent.change(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" }), { target: { value: QUESTION } });
    fireEvent.click(f.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(where()).toBe("/impact/threads/th1"));
    expect(calls.some((c) => c.url.startsWith("/v1/impact-requests"))).toBe(false);
  });

  it("브랜치를 붙이면 맥이 분석한다는 한 줄, 스레드는 받음 → 분석 → 올림 → 답 쓰기 를 보이다 답한다", async () => {
    let turn: AskTurn = { ...ANSWERED, targets: [], found: false, runId: undefined, answer: undefined, attach: RUN.input, attachLabel: "be develop…feature/x",
      requestId: "01RQ", state: "mac", mac: { stage: "requested", recent: false } };
    const calls = api(MODE_W, {
      "GET /v1/workspaces/ws1/impact/branches?source=src1": { branches: ["main", "feature/x"], default: "main", fromMac: true },
      "POST /v1/workspaces/ws1/impact/ask": askReply("mac"),
      "GET /v1/workspaces/ws1/impact/threads/th1": () => ({ body: thread([turn]) }),
    });
    const client = createQueryClient();
    renderApp("/impact", <Where />, client);
    const f = await form();
    const panel = await attachBranch(f);
    expect(await panel.findByText("맥이 마지막으로 알려 준 브랜치예요")).toBeInTheDocument();
    fireEvent.click(panel.getByRole("button", { name: "붙이기" }));
    expect(f.getByText("이 사본에는 저장소가 없어 붙인 브랜치·PR 은 연결된 맥이 git 으로 분석해 올리고, 그 결과 위에서 답해요.")).toBeInTheDocument();
    fireEvent.change(f.getByRole("textbox", { name: "무엇을 어떻게 바꾸나요? 무엇이 궁금한가요?" }), { target: { value: QUESTION } });
    fireEvent.click(f.getByRole("button", { name: "묻기" }));
    await waitFor(() => expect(where()).toBe("/impact/threads/th1"));
    expect(posts(calls)[0]!.body).toMatchObject({ attach: { kind: "diff", source: "src1", base: "main", head: "feature/x" } });

    const steps = await screen.findByRole("status", { name: t("today.progress") });
    expect(within(steps).getAllByRole("listitem").filter((li) => li.textContent !== "→").map((li) => li.textContent)).toEqual(["받음", "분석", "올림", "답 쓰기"]);
    expect(within(steps).getByText("받음")).toHaveAttribute("aria-current", "step");
    expect(screen.getByText(/맥이 한동안 요청을 확인하지 않았어요/)).toBeInTheDocument();

    turn = { ...turn, mac: { stage: "analyze", recent: true } };
    await client.refetchQueries({ queryKey: ["workspaces", "ws1", "impact", "thread", "th1"] });
    await waitFor(() => expect(within(screen.getByRole("status", { name: t("today.progress") })).getByText("분석")).toHaveAttribute("aria-current", "step"));

    turn = { ...ANSWERED, attach: RUN.input, attachLabel: "be develop…feature/x", targets: [], found: false };
    await client.refetchQueries({ queryKey: ["workspaces", "ws1", "impact", "thread", "th1"] });
    expect(await screen.findByRole("region", { name: "답" })).toBeInTheDocument();
    expect(await screen.findByRole("region", { name: "이 변경이 닿는 기능" })).toBeInTheDocument();
  });
});

describe("변경 영향 결과 /impact/runs/:id", () => {
  it("닿는 기능마다 기능 페이지 링크, 영향·규칙(#watch)·테스트·코드 위치(#code)", async () => {
    api(MODE_S);
    renderApp("/impact/runs/run9", <Where />);
    expect(await screen.findByRole("heading", { level: 1, name: "브랜치 feature/x" })).toBeInTheDocument();
    const region = within(await screen.findByRole("region", { name: "이 변경이 닿는 기능" }));
    const cards = within(region.getByRole("list", { name: "이 변경이 닿는 기능" })).getAllByRole("listitem").filter((li) => li.parentElement?.getAttribute("aria-label") === "이 변경이 닿는 기능");
    expect(cards).toHaveLength(2);
    const [orders, refunds] = cards.map((c) => within(c));
    expect(orders!.getByRole("link", { name: "주문" })).toHaveAttribute("href", "/features/orders");
    expect(orders!.getByText("질문이 가리킨 곳")).toBeInTheDocument();
    expect(orders!.getByRole("link", { name: "주문 금액은 0 보다 커야 한다" })).toHaveAttribute("href", "/features/orders#watch");
    expect(orders!.getByText("테스트 1개")).toBeInTheDocument();
    expect(orders!.getByRole("link", { name: "코드 위치" })).toHaveAttribute("href", "/features/orders#code");
    expect(refunds!.getByRole("link", { name: "환불" })).toHaveAttribute("href", "/features/refunds");
    expect(refunds!.getByText(/영향받는 코드 1곳/)).toBeInTheDocument();
    expect(refunds!.getByRole("link", { name: "환불은 7일 안에만" })).toHaveAttribute("href", "/features/refunds#watch");
    expect(refunds!.getByText("테스트 없는 곳 1")).toBeInTheDocument();
    expect(region.getByText("어느 기능에도 들지 않은 코드 1곳 — 전체 결과에서 봐요.")).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "전체 결과" })).toBeInTheDocument();
    fireEvent.click(orders!.getByRole("link", { name: "코드 위치" }));
    await waitFor(() => expect(where()).toBe("/features/orders#code"));
  });

  it("← 는 변경 영향으로, 섹션 메뉴는 변경 영향이 지금 섹션", async () => {
    api(MODE_S);
    renderApp("/impact/runs/run9");
    await screen.findByRole("region", { name: "이 변경이 닿는 기능" });
    const tabs = within(screen.getByRole("navigation", { name: "atlas 섹션" }));
    expect(tabs.getAllByRole("link").map((l) => l.textContent)).toEqual(["기능", "변경 영향", "변경 기록"]);
    expect(tabs.getByRole("link", { name: "변경 영향" })).toHaveAttribute("aria-current", "page");
    expect(document.querySelector(".fg-page__back")).toHaveAttribute("href", "/impact");
  });

  it("문서만 바꾼 브랜치는 실패가 아니라 '코드 변경 없음'과 바뀐 파일 수, 기능별·전체 결과는 없다", async () => {
    const docs: ImpactRun = { ...RUN, label: "be main…feat/focus-core", input: { kind: "diff", source: "src1", base: "main", head: "feat/focus-core" },
      graph: { ...RUN.graph!, seeds: [], nodes: [], policies: [], tests: { files: [], untested: [] },
        diff: { source: "be", base: "main", head: "feat/focus-core", files: [{ path: "docs/FOCUS.md", status: "A", inIndex: false }, { path: "README.md", status: "M", inIndex: false }] },
        noCodeChange: { files: 2, roles: { doc: 2 } }, stats: { ...RUN.graph!.stats, seeds: 0, nodes: 0, files: 0 } } };
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/runs/run9": docs });
    renderApp("/impact/runs/run9");
    const region = within(await screen.findByRole("region", { name: "코드 변경 없음" }));
    expect(region.getByText("바뀐 파일 2개: 문서 2")).toBeInTheDocument();
    expect(region.getByText("A docs/FOCUS.md")).toBeInTheDocument();
    expect(screen.queryByText(/분석하지 못했어요/)).toBeNull();
    expect(screen.queryByRole("region", { name: "이 변경이 닿는 기능" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "전체 결과" })).toBeNull();
  });

  it("바뀐 코드가 지도에 없는 브랜치(scripts/ 등)는 실패가 아니라 '지도에 없는 코드 변경'과 그 수", async () => {
    const unread: ImpactRun = { ...RUN, label: "be develop…hotfix/fee", input: { kind: "diff", source: "src1", base: "develop", head: "hotfix/fee" },
      graph: { ...RUN.graph!, seeds: [], nodes: [], policies: [], tests: { files: [], untested: [] },
        diff: { source: "be", base: "develop", head: "hotfix/fee", files: [{ path: "scripts/seed-fee.ts", status: "A", inIndex: false }, { path: "scripts/수가_2027.csv", status: "A", inIndex: false },
          { path: "src/submodules/utilities", status: "M", inIndex: false, submodule: true }] },
        noCodeChange: { files: 3, roles: { code: 1, data: 1, submodule: 1 }, unread: 1 }, stats: { ...RUN.graph!.stats, seeds: 0, nodes: 0, files: 0 } } };
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/runs/run9": unread });
    renderApp("/impact/runs/run9");
    const region = within(await screen.findByRole("region", { name: "지도에 없는 코드 변경" }));
    expect(region.getByText("바뀐 파일 3개: 코드 1 · 데이터 파일 1 · 서브모듈 포인터 1")).toBeInTheDocument();
    expect(region.getByText("A scripts/수가_2027.csv")).toBeInTheDocument();
    expect(region.getByText(/바뀐 코드 파일 1개가 atlas 가 읽은 코드에 없어요/)).toBeInTheDocument();
    expect(screen.queryByText(/분석하지 못했어요/)).toBeNull();
  });

  it("결과 머리줄: 저장소 이름이 든 label · 시각, label 이 비면 앞에 '·' 없이 시각만", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/runs/run9": { ...RUN, label: "" } });
    renderApp("/impact/runs/run9");
    const full = within(await screen.findByRole("region", { name: "전체 결과" }));
    const head = full.getAllByText((_, el) => el?.tagName === "P" && /2026/.test(el.textContent ?? ""))[0]!;
    expect(head.textContent?.trim().startsWith("·")).toBe(false);
  });

  it("Witems 사본의 브랜치·PR 결과는 다시 분석이 없다(사본엔 git 이 없다)", async () => {
    api(MODE_W);
    renderApp("/impact/runs/run9");
    await screen.findByRole("region", { name: "이 변경이 닿는 기능" });
    expect(screen.queryByRole("button", { name: "다시 분석" })).toBeNull();
  });
});

describe("휴대폰 폭(390px) 배치", () => {
  it("누르는 줄·✕ 는 44px(min-h-touch) 이상, 긴 이름은 줄을 바꾸고 고정 폭이 없다", async () => {
    const long = { key: "be:src/very/long/path/for/a/phone/screen/refunds-with-reasons.ts#createRefundWithReason", label: "be:src/very/long/path/for/a/phone/screen/refunds-with-reasons.ts#createRefundWithReason" };
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, targets: [TARGETS[0]!, long] }]) });
    renderApp("/impact/threads/th1");
    const found = within(await screen.findByRole("list", { name: "질문에서 찾은 대상" }));
    const x = found.getByRole("button", { name: `${long.label} 빼고 다시 분석` });
    expect(x.className).toContain("min-h-touch");
    expect(x.className).toContain("min-w-touch");
    expect(found.getByText(long.label).className).toMatch(/break-(all|words)/);
    expect(screen.getByRole("link", { name: "전체 결과 보기" }).className).toContain("min-h-touch");
    const html = document.body.innerHTML;
    expect(html).not.toMatch(/\bw-\[\d+px\]/);
    expect(html).not.toMatch(/\bmin-w-\[\d+px\]/);
  });

  it("PR 고르기의 줄도 44px 이상이고 줄을 바꾼다", async () => {
    api(MODE_S);
    renderApp("/impact");
    const f = await form();
    fireEvent.click(f.getByRole("button", { name: "PR 붙이기" }));
    const pr = await f.findByRole("button", { name: /환불 기간 늘리기/ });
    expect(pr.className).toContain("min-h-touch");
    expect(pr.className).toContain("min-w-0");
  });
});

describe("featureGroups", () => {
  it("묶기: 바꾼 곳의 기능 먼저, 규칙은 곳 또는 기능 카드로, 테스트는 부르는 곳으로", () => {
    const by = groupByFeature(RUN.graph!, [ORDERS, REFUNDS]);
    expect(by.groups.map((g) => [g.feature.id, g.changed.length, g.impacted.length, g.rules.map((r) => r.cardId), g.tests.length, g.untested]))
      .toEqual([["orders", 1, 0, ["c1"], 1, 0], ["refunds", 0, 1, ["c2"], 0, 1]]);
    expect(by.outside).toBe(1);
  });

  it("이름: 기능 이름 → 브랜치 → PR → label", () => {
    expect(runName({ kind: "symbols", targets: ["be:src/routes/orders.ts#create", "be:src/routes/refunds.ts"] }, "x", [ORDERS, REFUNDS], t)).toBe("주문 외 1개");
    expect(runName({ kind: "symbols", targets: ["be:src/none.ts"] }, "be:src/none.ts", [ORDERS], t)).toBe("be:src/none.ts");
    expect(runName({ kind: "pr", pr: 12, source: "shop/be" }, "x", [], t)).toBe("PR #12");
  });
});

describe("변경 영향 스레드 — 영향받는 곳 전체 목록", () => {
  const items: AnswerSentence[] = [
    { section: "summary", text: "주문 화면과 정산이 닿습니다.", grade: "code", refs: [1] },
    { section: "decide", area: "주문", headline: "사유를 따로 저장할까?", text: "환불 사유를 따로 저장할지 정해야 한다.", grade: "code", refs: [1] },
    { section: "risk", area: "정산", headline: "옛 환불은 빈 사유", text: "사유 없는 옛 환불은 빈 값이다.", grade: "inferred", refs: [2] },
  ];
  const flow = {
    stations: [{ layer: "srv" as const, names: ["create"], code: ["be:src/routes/orders.ts#create"] }],
    areas: [{ name: "주문", station: "srv" as const, kind: "code" as const, start: true, layer: "srv" as const }, { name: "정산", layer: "srv" as const }],
  };
  const owners = {
    byItem: [[], [{ identityId: "a", displayName: "Alice" }], [{ identityId: "b", displayName: "Bob" }]],
    people: [{ identityId: "a", displayName: "Alice", areas: ["주문"], items: 1 }, { identityId: "b", displayName: "Bob", areas: ["정산"], items: 1 }],
  };
  const places = {
    list: [
      { source: "be", path: "src/routes/orders.ts", symbol: "src/routes/orders.ts#create", layer: "srv" as const, fix: true, reached: true, refs: 1, problems: [1], tested: "yes" as const,
        owners: [{ identityId: "a", displayName: "Alice" }] },
      { source: "be", path: "src/routes/refunds.ts", layer: "srv" as const, reached: true, refs: 1, problems: [2], tested: "no" as const, owners: [{ identityId: "b", displayName: "Bob" }] },
      { source: "be", path: "src/util/money.ts", layer: "srv" as const, reached: true, refs: 0, tested: "no" as const, owners: [] },
    ],
    folded: 2,
  };

  it("결론 → 확인할 문제·얘기할 사람 → 영향받는 곳(층별) → 접힌 「그림으로 보기」, 문제·사람을 고르면 그 곳이 표시된다", async () => {
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: { ...ANSWERED.answer!, items }, flow, owners, places }]) });
    renderApp("/impact/threads/th1");
    const region = await screen.findByRole("region", { name: "번지는 흐름" });
    const view = within(region);
    const list = await view.findByRole("region", { name: "영향받는 곳" });
    // 리포트 칸: 결론 띠 → 확인할 문제 칸 → 얘기할 사람 칸 → 영향받는 곳 칸 → 그림 칸(접힘), 칸마다 테두리·면·칸 머리
    for (const el of [view.getByRole("region", { name: "확인할 문제" }), view.getByRole("region", { name: "얘기할 사람" }), list, view.getByRole("region", { name: "그림으로 보기" })]) {
      expect(el.className).toContain("border-line bg-canvas-elevated");
    }
    expect(list.querySelector("header h3")).toHaveTextContent("영향받는 곳3");
    expect(screen.getByRole("region", { name: "짧은 답" }).compareDocumentPosition(region) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(view.getByRole("region", { name: "확인할 문제" }).compareDocumentPosition(list) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // 곳의 이름: 기능 데이터의 이름(주문 기능의 API) 먼저, 코드 경로는 작게 아래. 이름이 없으면 파일 이름
    const rows = within(within(list).getByRole("list", { name: "서버" })).getAllByRole("listitem");
    expect(rows.map((li) => li.dataset.place)).toEqual(["be:src/routes/orders.ts", "be:src/routes/refunds.ts", "be:src/util/money.ts"]);
    await waitFor(() => expect(rows[0]).toHaveTextContent(/^고칠 곳주문src\/routes\/orders\.ts/));
    // 파일 이름으로 대신한 줄은 가볍게, 아래 경로 줄은 폴더만(파일 이름을 두 번 쓰지 않음)
    expect(rows[2]).toHaveTextContent(/^확인만money\.tssrc\/util\/테스트 없음$/);
    expect(rows[2]!.querySelector("[data-fallback]")!.className).toContain("font-mono text-xs text-fg-secondary");
    expect(list).toHaveTextContent("약하게 닿아 접어 둔 곳 2곳은 전체 결과에 있어요.");
    expect(within(list).getByRole("link", { name: "전체 결과" })).toHaveAttribute("href", "/impact/runs/run9?thread=th1");
    // 흐름 그림은 접혀 있다 — 펴면 정거장
    const fold = view.getByRole("button", { name: "그림으로 보기" });
    expect(fold).toHaveAttribute("aria-expanded", "false");
    expect(view.queryByRole("heading", { name: /^1\. 서버/ })).toBeNull();
    fireEvent.click(fold);
    expect(view.getByRole("heading", { name: /^1\. 서버/ })).toBeInTheDocument();
    // 문제 줄을 고르면 그 문제가 걸린 곳이 칠해진다
    const problems = within(view.getByRole("region", { name: "확인할 문제" })).getAllByRole("button");
    fireEvent.click(problems[1]!);
    const lit = () => within(list).getAllByRole("listitem").filter((li) => li.hasAttribute("data-lit")).map((li) => li.dataset.place);
    expect(lit()).toEqual(["be:src/routes/refunds.ts"]);
    fireEvent.click(problems[1]!);
    expect(lit()).toEqual([]);
    // 사람을 고르면 그 사람이 담당인 곳에 왼쪽 줄
    fireEvent.click(within(view.getByRole("list", { name: "얘기할 사람" })).getAllByRole("button")[0]!);
    expect(within(list).getAllByRole("listitem").filter((li) => li.hasAttribute("data-mine")).map((li) => li.dataset.place)).toEqual(["be:src/routes/orders.ts"]);
  });

  it("이 변경이 닿는 기능은 기능마다 한 줄: 이름 · 영향 코드 n곳 · 규칙 · 테스트 n · 코드 위치", async () => {
    // 칸 바깥 폭을 넓게(칸 배치 기준 이상)
    const rect = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 900, height: 0, x: 0, y: 0, top: 0, left: 0, right: 900, bottom: 0, toJSON: () => ({}) } as DOMRect);
    api(MODE_S, { "GET /v1/workspaces/ws1/impact/threads/th1": thread([{ ...ANSWERED, answer: { ...ANSWERED.answer!, items }, flow, owners, places }]) });
    renderApp("/impact/threads/th1");
    const card = await screen.findByRole("region", { name: "이 변경이 닿는 기능" });
    expect(card.className).toContain("border-line bg-canvas-elevated");
    const region = within(card);
    const rows = await waitFor(() => {
      const r = within(region.getByRole("list", { name: "이 변경이 닿는 기능" })).getAllByRole("listitem");
      expect(r.length).toBeGreaterThan(0);
      return r;
    });
    const orders = rows.find((li) => li.textContent?.startsWith("주문"))!;
    expect(orders.textContent).toMatch(/^주문질문이 가리킨 곳영향받는 코드 \d+곳확인된 규칙 1테스트 \d+개코드 위치$/);
    expect(within(orders).getByRole("link", { name: "확인된 규칙 1" })).toHaveAttribute("href", "/features/orders#watch");
    expect(within(orders).getByRole("link", { name: "코드 위치" })).toHaveAttribute("href", "/features/orders#code");
    // 넓은 폭: 목록 전체가 한 격자 — 줄마다 같은 칸 수(이름 + 항목 5칸), 없는 규칙도 빈 칸으로 자리를 지켜 항목 x 가 줄마다 같다
    expect(region.getByRole("list", { name: "이 변경이 닿는 기능" }).className).toContain("grid-cols-[minmax(0,1fr)_repeat(5,max-content)]");
    for (const li of rows) {
      expect(li.className).toContain("grid-cols-subgrid");
      expect(1 + li.children[1]!.children.length).toBe(6);
    }
    rect.mockRestore();
  });
});

describe("이 변경이 닿는 기능 — 질문 화면에서는 앞 몇 개만", () => {
  it("limit 을 넘는 기능은 접혀 있고 [기능 n개 더 보기]로 펼치고 [기능 접기]로 다시 접는다", async () => {
    api(MODE_S);
    renderApp("/impact", <ByFeature ws="ws1" graph={RUN.graph!} limit={1} />);
    const more = await screen.findByRole("button", { name: "기능 1개 더 보기" });
    const region = screen.getAllByRole("region", { name: "이 변경이 닿는 기능" }).at(-1)!;
    expect(within(region).queryByRole("heading", { name: /환불/ }) ?? within(region).queryByText("환불")).toBeNull();
    fireEvent.click(more);
    expect(within(region).getAllByText("환불").length).toBeGreaterThan(0);
    expect(screen.getByRole("button", { name: "기능 접기" })).toHaveAttribute("aria-expanded", "true");
  });
});
