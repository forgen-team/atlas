import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useLocation, useNavigate } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { setLang } from "@/src/shared/i18n";
import { mockApi, renderApp, type Call } from "@/src/test/api";
import { openPageMenu } from "@/src/test/menu";
import type { Answer, Pack, Thread } from "../api";

const WS = { id: "ws1", name: "Orbit 주문", dbFile: "ws1.db", createdAt: "2026-11-25T00:00:00Z" };

function Where() {
  const { pathname, search } = useLocation();
  return <output data-testid="where">{`${pathname}${search}`}</output>;
}
const where = () => screen.getByTestId("where").textContent;

/** 브라우저 뒤로(MemoryRouter 에서 navigate(-1)). */
function Back() {
  const navigate = useNavigate();
  return <button type="button" onClick={() => navigate(-1)}>test-back</button>;
}

const PACK: Pack = {
  question: "토큰은 어디서 만들어지나", snapshotGroup: "s1", hash: "abc", concepts: [{ key: "토큰", terms: ["token", "토큰"] }],
  items: [{
    ref: "E1", source: "symbol", score: 30, matched: ["토큰"], label: "auth/src/auth/token.ts:1-4 @a1b2c3d",
    evidence: { id: "", kind: "code_span", state: "live", quote: "export function createAuthToken() {\n  const ttl = 30;\n}", locator: { repo: "auth", path: "src/auth/token.ts", startLine: 1, endLine: 4, commit: "a1b2c3d4" } },
  }],
};

const CLAIM = {
  text: "`createAuthToken` 은 `ttl` 을 30 으로 둔다.", grade: "code" as const, conflict: false,
  evidence: [{ ref: "E1", verify: { literals: [{ kind: "identifier", text: "`createAuthToken`", norm: "createAuthToken", found: true }], matched: ["`createAuthToken`"], missing: [], ok: true } }],
};

const ANSWER: Answer = {
  mode: "llm", claims: [CLAIM], unknowns: [{ question: "토큰은 Redis 에 저장된다 — 맞나요?", why: "검증 실패: 근거 묶음에 없는 id", fromClaim: "토큰은 Redis 에 저장된다." }],
  unseen: ["런타임 설정"], removed: [{ claim: "토큰은 Redis 에 저장된다.", ref: "E9", reason: "근거 묶음에 없는 id" }], removedEvidence: 1, removedClaims: 1,
  prediction: { matched: [0], missed: [], wrong: ["60"], found: ["createAuthToken"] },
};

const thread = (over: Partial<NonNullable<Thread["turns"]>[number]> = {}): Thread => ({
  id: "t1", title: "토큰은 어디서 만들어지나", createdAt: "2026-11-26T00:00:00Z", lastAt: "2026-11-26T00:00:00Z", turnCount: 1,
  turns: [{ id: "u1", threadId: "t1", question: "토큰은 어디서 만들어지나", prediction: "createAuthToken 에서 60", pack: PACK, answer: ANSWER, createdAt: "2026-11-26T00:00:00Z", ...over }],
});

type Reply = object | ((c: Call) => { status?: number; body?: unknown });

function routes(mode: "S" | "W", extra: Record<string, Reply> = {}): Record<string, Reply> {
  return {
    "GET /v1/mode": mode === "W" ? { mode: "witems", readOnly: true } : { mode: "standalone" },
    "GET /v1/workspaces": { workspaces: [WS] },
    "GET /v1/today-cards?detail=1&ws=ws1": [],
    "GET /v1/workspaces/ws1/ask/threads": { threads: [] },
    "GET /v1/workspaces/ws1/ask/threads/t1": thread(),
    "GET /v1/workspaces/ws1/features": { features: [] },
    ...extra,
  };
}

function sseStream() {
  let ctrl!: ReadableStreamDefaultController<Uint8Array>;
  const stream = new ReadableStream<Uint8Array>({ start(c) { ctrl = c; } });
  const enc = new TextEncoder();
  return {
    response: new Response(stream, { status: 200, headers: { "Content-Type": "text/event-stream" } }),
    push: (event: string, data: unknown) => ctrl.enqueue(enc.encode(`event: ${event}\ndata: ${JSON.stringify(data)}\n\n`)),
    close: () => ctrl.close(),
  };
}

/** mockApi 위에 POST …/ask 만 흘려 주는 SSE 응답으로 바꾼다. */
function withStream(calls: Call[], sse: ReturnType<typeof sseStream>) {
  const inner = globalThis.fetch;
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    if (init?.method === "POST" && String(input) === "/v1/workspaces/ws1/ask") {
      calls.push({ method: "POST", url: String(input), body: JSON.parse(String(init.body)) });
      return sse.response;
    }
    return inner(input, init);
  }));
}

function stubClipboard() {
  const writeText = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  return writeText;
}

/** 접힌 구역(Fold)을 펼친다 — 이미 펼쳐져 있으면 그대로. */
async function openFold(name: string) {
  const region = await screen.findByRole("region", { name });
  const toggle = within(region).getAllByRole("button", { name: new RegExp(name) })[0]!;
  if (toggle.getAttribute("aria-expanded") === "false") { fireEvent.click(toggle); }
  return region;
}

/** 답의 「동작 흐름」은 접혀 있다(결정 17) — 펼친 뒤 그 안의 흐름도. */
async function openFlow() {
  const fold = await openFold("동작 흐름");
  return within(fold).findByRole("region", { name: "동작 흐름" });
}

/** 역할이 없는 옛 답의 문장은 「코드로 보면」 안에 있다 — 펼친 뒤 n번 주장. */
async function codeClaim(number: number) {
  const fold = await openFold("코드로 보면");
  return within(fold).findByRole("listitem", { name: `${number}번 주장` });
}

const article = () => screen.findByRole("article", { name: "질문: 토큰은 어디서 만들어지나" });

const ORDERS_FEATURE = {
  id: "orders", name: "주문", named: true, nameBy: "ai", words: ["order"], main: "be:POST /orders",
  routes: [{ key: "be:POST /orders", label: "POST /orders", target: "be:src/routes/orders.ts", callers: 1 }],
  journeys: null, sources: ["be"], files: ["be:src/orders/service.ts"], tables: null, cards: null, owners: null, changes: 4, window: "90d",
  people: [{ name: "dev-a", commits: 3 }, { name: "dev-b", commits: 0 }], mainTables: null,
};
const GROUPS = [{ id: "g1", name: "주문·결제", steps: [{ id: "orders" }], other: [] }];

const UNKNOWNS_TITLE = "근거로 확인 못 한 것 · 담당자에게 물어볼 질문";

/** 「근거로 확인 못 한 것」은 접지 않는다(결정 27) — 그 구역. */
async function openUnknowns() {
  const region = await screen.findByRole("region", { name: UNKNOWNS_TITLE });
  expect(within(region).queryByRole("button", { name: new RegExp(UNKNOWNS_TITLE) })).toBeNull();
  return region;
}

/** 정의 목록의 한 줄: dt 이름 → 그 dd. */
function detail(region: HTMLElement, term: string): HTMLElement {
  const dt = within(region).getByText(term, { selector: "dt" });
  return dt.nextElementSibling as HTMLElement;
}

describe("묻기 — 맨 위 묻기 창과 새 질문 `/answers?q=`", () => {
  it("묻기 창에 적고 Enter → /answers?q= 에서 바로 묻고(근거 묶음 → 진행 → 검증된 주장) 끝나면 /answers/:id 로 바꾼다", async () => {
    const calls = mockApi(routes("S"));
    const sse = sseStream();
    withStream(calls, sse);
    renderApp("/", <Where />);
    const box = await screen.findByRole("searchbox", { name: "무엇이든 묻기" });
    fireEvent.change(box, { target: { value: "토큰은 어디서 만들어지나" } });
    fireEvent.submit(box.closest("form")!);
    await waitFor(() => expect(where()).toBe(`/answers?q=${encodeURIComponent("토큰은 어디서 만들어지나")}`));
    expect(screen.queryByRole("checkbox")).toBeNull();

    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ question: "토큰은 어디서 만들어지나" }));
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
    const turn = await article();
    const step = () => within(turn).getByRole("status", { name: "진행 상태" }).querySelector("[aria-current=step]")?.textContent;
    await act(async () => { sse.push("status", { phase: "searching" }); });
    await waitFor(() => expect(step()).toBe("근거 찾는 중…"));
    await act(async () => { sse.push("pack", { threadId: "t1", turnId: "u1", pack: PACK }); sse.push("status", { phase: "writing" }); });
    await waitFor(() => expect(step()).toBe("답 쓰는 중…"));
    // 근거 묶음은 답 쓰는 중에도 접힌 채
    expect(within(turn).getByRole("button", { name: /근거 묶음/ })).toHaveAttribute("aria-expanded", "false");
    await act(async () => { sse.push("delta", { index: 0, claim: { ...CLAIM, role: "answer" } }); });
    expect(await within(turn).findByRole("listitem", { name: "1번 주장" })).toHaveTextContent("근거 등급 코드로 확인됨");
    await act(async () => { sse.push("verified", { threadId: "t1", turnId: "u1", answer: { ...ANSWER, claims: [{ ...CLAIM, role: "answer" }] } }); });
    // 검증에서 빠진 것은 접힌 구역 — 펼쳐야 보인다
    fireEvent.click(await within(turn).findByRole("button", { name: /검증에서 빠진 것/ }));
    expect(await within(turn).findByText("검증에서 빠짐 2 (근거 1 · 주장 1)")).toBeInTheDocument();
    expect(within(turn).getByText(/일치 1 \/ 빠뜨림 0 \/ 틀림 1/)).toBeInTheDocument();
    await act(async () => { sse.push("done", { threadId: "t1", turnId: "u1" }); sse.close(); });
    await waitFor(() => expect(where()).toBe("/answers/t1"));
    // 다시 묻지 않는다(주소가 바뀌어도 한 번)
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
  });

  it("넓게 보기로 물었으면 답 주소에도 ?wide=1 이 남는다", async () => {
    const calls = mockApi(routes("S"));
    const sse = sseStream();
    withStream(calls, sse);
    renderApp(`/answers?q=${encodeURIComponent("토큰은 어디서 만들어지나")}&wide=1`, <Where />);
    await waitFor(() => expect(calls.some((c) => c.method === "POST")).toBe(true));
    await act(async () => { sse.push("pack", { threadId: "t1", turnId: "u1", pack: PACK }); sse.push("done", { threadId: "t1", turnId: "u1" }); sse.close(); });
    await waitFor(() => expect(where()).toBe("/answers/t1?wide=1"));
  });

  it("질문 없이 /answers 로 오면 기능 목록(/)으로 — 묻기 입력 화면은 따로 없다", async () => {
    const calls = mockApi(routes("S"));
    renderApp("/answers", <Where />);
    await waitFor(() => expect(where()).toBe("/"));
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("묻기 창을 누르면 최근 질문이 펼쳐지고(같은 글은 한 번), 누르면 그 답이 같은 칸에 열린다", async () => {
    const dup = { ...thread(), id: "t2", lastAt: "2026-11-25T00:00:00Z" };
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads": { threads: [thread(), dup] } }));
    renderApp("/", <Where />);
    const box = await screen.findByRole("searchbox", { name: "무엇이든 묻기" });
    expect(box).toHaveAttribute("aria-expanded", "false");
    fireEvent.focus(box);
    const recent = await waitFor(() => within(document.getElementById(box.getAttribute("aria-controls")!)!).getByRole("region", { name: "최근 질문" }));
    const links = within(recent).getAllByRole("link");
    expect(links).toHaveLength(1);
    expect(links[0]).toHaveAttribute("href", "/answers/t1");
    fireEvent.click(links[0]!);
    await waitFor(() => expect(where()).toBe("/answers/t1"));
    expect(await article()).toBeInTheDocument();
  });

  it("첫 사용 중이면 공용 빈 상태로 첫 사용 카드에 보내고 묻지 않는다", async () => {
    const calls = mockApi(routes("S", { "GET /v1/today-cards?detail=1&ws=ws1": [{ id: "setup", kind: "todo", title: "첫 사용", rows: [], more: { label: "", href: "/" }, asOf: "" }] }));
    renderApp(`/answers?q=${encodeURIComponent("주문은 어떻게 저장되나")}`);
    expect(await screen.findByText("아직 모은 자료가 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "첫 사용 이어 하기" })).toHaveAttribute("href", "/");
    expect(calls.some((c) => c.method === "POST")).toBe(false);
  });

  it("AI 공급자가 꺼져 있으면 배너 하나 + AI 켜기(S)", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/settings/llm": { provider: "none" } }));
    renderApp("/answers/t1");
    const banner = await screen.findByRole("status", { name: "AI 꺼짐" });
    expect(within(banner).getByRole("link", { name: "AI 켜기" })).toHaveAttribute("href", "/settings/ai");
    expect(screen.getAllByRole("status", { name: "AI 꺼짐" })).toHaveLength(1);
  });
});

describe("답의 첫 높이(결정 17) — 업무 말 먼저, 코드 흐름은 접어서", () => {
  const leadThread = (over: Partial<Thread> = {}) => ({
    ...thread({ pack: { ...PACK, flow: { start: "be:POST /orders", label: "POST /orders", steps: [
      { id: "r", kind: "route", label: "POST /orders", source: "be" }, { id: "t", kind: "table", label: "orders", source: "be", parent: "r", op: "insert" },
    ] } } as Pack, answer: { ...ANSWER, claims: [{ ...CLAIM, text: "주문을 넣으면 주문 표에 한 줄이 남는다.", evidence: [], role: "answer" as const }, { ...CLAIM, role: "behavior" as const }] } }),
    ...over,
  });

  it("짧은 답 → 관련 기능(챙길 사람·최근 변경) → 접힌 동작 흐름 순서", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": leadThread(), "GET /v1/workspaces/ws1/features": { features: [ORDERS_FEATURE] } }));
    renderApp("/answers/t1");
    const lead = await screen.findByRole("region", { name: "짧은 답" });
    expect(lead).toHaveTextContent("주문을 넣으면 주문 표에 한 줄이 남는다.");
    const context = await screen.findByRole("region", { name: "관련 기능" });
    expect(within(context).getByRole("link", { name: "기능 페이지: 주문" })).toHaveAttribute("href", "/features/orders");
    expect(context).toHaveTextContent("dev-a");
    // 기준 기간·문구는 영향 결과의 "신경 쓸 사람"과 같다(감사 N3)
    expect(context).toHaveTextContent("최근 90일 3커밋");
    expect(context).toHaveTextContent("기록상 담당");
    // 고친 사람이 있으면 기능 전체 커밋 수를 한 번 더 쓰지 않는다(감사 S13)
    expect(context).not.toHaveTextContent("최근 90일 4커밋");
    expect(context.textContent?.match(/최근 90일/g)).toHaveLength(1);
    const fold = screen.getByRole("region", { name: "동작 흐름" });
    expect(within(fold).getByRole("button", { name: /동작 흐름/ })).toHaveAttribute("aria-expanded", "false");
    expect(within(fold).queryByRole("region", { name: "동작 흐름" })).toBeNull();
    expect(lead.compareDocumentPosition(context) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(context.compareDocumentPosition(fold) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // 다시 묻기 안내는 업무 말 답이 있으면 없다
    expect(screen.queryByRole("link", { name: "다시 묻기" })).toBeNull();
  });

  it("관련 기능을 누르면 같은 칸에서 기능 페이지(묶음 칸은 그대로), 뒤로 가면 그 답", async () => {
    mockApi(routes("S", {
      "GET /v1/workspaces/ws1/ask/threads/t1": leadThread(),
      "GET /v1/workspaces/ws1/features": { features: [ORDERS_FEATURE], groups: GROUPS },
      "GET /v1/workspaces/ws1/features/orders": { ...ORDERS_FEATURE, chart: null, related: [], rules: [] },
    }));
    renderApp("/answers/t1", <><Where /><Back /></>);
    fireEvent.click(await screen.findByRole("link", { name: "기능 페이지: 주문" }));
    await waitFor(() => expect(where()).toBe("/features/orders"));
    const groups = screen.getByRole("navigation", { name: "업무 묶음" });
    await waitFor(() => expect(within(groups).getByRole("link", { name: /주문·결제/ })).toHaveAttribute("aria-current", "page"));
    fireEvent.click(screen.getByRole("button", { name: "test-back" }));
    await waitFor(() => expect(where()).toBe("/answers/t1"));
    expect(await screen.findByRole("region", { name: "짧은 답" })).toBeInTheDocument();
  });

  it("묶음 숨기기(?wide=1)는 묶음 칸을 접고 주소에 남는다 — 이름과 툴팁으로 하는 일을 알린다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": leadThread(), "GET /v1/workspaces/ws1/features": { features: [ORDERS_FEATURE], groups: GROUPS } }));
    renderApp("/answers/t1", <Where />);
    expect(await screen.findByRole("navigation", { name: "업무 묶음" })).toBeInTheDocument();
    const hide = await screen.findByRole("button", { name: "묶음 숨기기" });
    expect(hide).toHaveAttribute("title", "왼쪽 업무 묶음 목록을 접어 답을 넓게 봐요");
    fireEvent.click(hide);
    await waitFor(() => expect(where()).toBe("/answers/t1?wide=1"));
    expect(screen.queryByRole("navigation", { name: "업무 묶음" })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "묶음 보기" }));
    await waitFor(() => expect(where()).toBe("/answers/t1"));
    expect(await screen.findByRole("navigation", { name: "업무 묶음" })).toBeInTheDocument();
  });

  it("업무 말 답이 없는 옛 답: 그 자리에 다시 묻기(같은 질문으로 /answers?q=), 문장은 「코드로 보면」 안", async () => {
    mockApi(routes("S"));
    renderApp("/answers/t1");
    const reask = await screen.findByRole("link", { name: "다시 묻기" });
    expect(reask).toHaveAttribute("href", `/answers?q=${encodeURIComponent("토큰은 어디서 만들어지나")}`);
    expect(screen.getByText("업무 말로 된 요약이 없는 답이에요.")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "짧은 답" })).toBeNull();
    expect(screen.queryByRole("listitem", { name: "1번 주장" })).toBeNull();
    expect(await codeClaim(1)).toHaveTextContent("ttl");
  });

  it("페이지 제목이 첫 질문이면 답 카드에 질문을 다시 쓰지 않는다 — 제목이 잘렸으면(긴 질문) 카드에 질문 전문", async () => {
    mockApi(routes("S"));
    const first = renderApp("/answers/t1");
    const turn = await article();
    expect(await screen.findByRole("heading", { level: 1, name: "토큰은 어디서 만들어지나" })).toBeInTheDocument();
    expect(within(turn).queryByRole("heading", { name: "토큰은 어디서 만들어지나" })).toBeNull();
    first.unmount();

    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": { ...thread(), title: "토큰은 어디서…" } }));
    renderApp("/answers/t1");
    const card = await article();
    expect(within(card).getByRole("heading", { level: 2, name: "토큰은 어디서 만들어지나" })).toBeInTheDocument();
  });
});

describe("동작 흐름도", () => {
  const step = (id: string, kind: string, label: string, source: string, extra: object = {}) => ({ id, kind, label, source, ...extra });
  const FLOW = {
    start: "be:POST /orders", label: "POST /orders", more: 2, others: [{ start: "be:PATCH /orders/:id", label: "PATCH /orders/:id" }],
    steps: [
      step("c", "file", "orderApi.ts", "fe", { caller: true, ref: "E1" }),
      step("r", "route", "POST /orders", "be", { target: "be:src/routes/orders.ts" }),
      step("s", "function", "OrderService.create", "be", { parent: "r", sub: "src/orders/service.ts:12", target: "be:src/orders/service.ts#OrderService.create", ref: "E1" }),
      ...["orders", "items", "stock", "coupons", "points", "logs"].map((t, i) => step(`t${i}`, "table", t, "be", { parent: "s", op: i === 0 ? "insert" : "select" })),
    ],
  };
  const flowThread = () => thread({ pack: { ...PACK, flow: FLOW } as Pack, answer: { ...ANSWER, claims: [{ ...CLAIM, role: "answer" }] } });

  it("층 4줄 위에 상자, 저장소를 건너는 화살표에 이름표, 표 읽기·쓰기 이름표, 표가 많으면 접는다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": flowThread() }));
    renderApp("/answers/t1");
    const flow = await openFlow();
    for (const lane of ["화면", "API", "서비스", "DB·외부"]) { expect(within(flow).getAllByText(lane).length).toBeGreaterThan(0); }
    expect(within(flow).getByText("→ be")).toBeInTheDocument();
    expect(within(flow).getByText("쓰기")).toBeInTheDocument();
    expect(within(flow).getAllByText("읽기")).toHaveLength(2);
    expect(within(flow).queryByText("coupons")).toBeNull();
    fireEvent.click(within(flow).getByRole("button", { name: "표 3개 더" }));
    expect(await within(flow).findByText("coupons")).toBeInTheDocument();
    expect(within(flow).getAllByText("읽기")).toHaveLength(5);
    // 업무 말 답 → 흐름도 순서, 흐름도는 답 안 놓인 칸 폭(화면 밖으로 튀어나가는 브레이크아웃 없음)
    const lead = screen.getByRole("region", { name: "짧은 답" });
    expect(lead.compareDocumentPosition(flow) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect((await article()).contains(flow)).toBe(true);
    expect(flow.className).not.toMatch(/translate|100vw/);
  });

  it("상자를 누르면 그 코드와 [이걸 바꾸면?]이 열리고, 누르면 그 코드가 든 기능 페이지에서 영향 분석 결과를 본다", async () => {
    const calls = mockApi(routes("S", {
      "GET /v1/workspaces/ws1/ask/threads/t1": flowThread(),
      "GET /v1/workspaces/ws1/features": { features: [{ ...ORDERS_FEATURE, people: null, changes: 0 }] },
      "POST /v1/workspaces/ws1/impact": { id: "r9", label: "x", state: "running", input: { kind: "symbols", targets: ["be:src/orders/service.ts#OrderService.create"] }, createdAt: "2026-12-02T00:00:00Z" },
    }));
    renderApp("/answers/t1", <Where />);
    const flow = await openFlow();
    fireEvent.click(within(flow).getByRole("button", { name: /OrderService\.create/ }));
    const detail = await within(flow).findByRole("region", { name: "OrderService.create 코드", hidden: true });
    expect(await screen.findByText(/const ttl = 30/)).toBeInTheDocument();
    // 폰 폭(jsdom)에서는 코드가 하단 Sheet 로 열려 뒤쪽이 가려진다 — 가려진 단추도 찾는다
    fireEvent.click(within(detail).getByRole("button", { name: "이걸 바꾸면?", hidden: true }));
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ kind: "symbols", targets: ["be:src/orders/service.ts#OrderService.create"] }));
    await waitFor(() => expect(where()).toBe("/features/orders?run=r9"));
  });

  it("그 코드가 든 기능이 없으면 [이걸 바꾸면?]도 \"지도에서 보기\"도 없고, 더 있는 단계는 글이다", async () => {
    const calls = mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": flowThread(), "GET /v1/workspaces/ws1/features": { features: [] } }));
    renderApp("/answers/t1");
    const flow = await openFlow();
    await waitFor(() => expect(calls.some((c) => c.url === "/v1/workspaces/ws1/features")).toBe(true));
    await act(async () => { await Promise.resolve(); });
    // 관련 기능도 없다
    expect(screen.queryByRole("region", { name: "관련 기능" })).toBeNull();
    fireEvent.click(within(flow).getByRole("button", { name: /OrderService\.create/ }));
    const detail = await within(flow).findByRole("region", { name: "OrderService.create 코드", hidden: true });
    expect(within(detail).queryByRole("button", { name: "이걸 바꾸면?", hidden: true })).toBeNull();
    expect(within(detail).queryByRole("link", { name: /지도에서 보기/, hidden: true })).toBeNull();
    expect(within(flow).queryByRole("link", { name: /2단계 더/ })).toBeNull();
    expect(within(flow).getByText(/2단계 더/)).toBeInTheDocument();
  });
});

describe("대화 — 단독판(S)", () => {
  it("업무 말 답이 먼저 보이고, 코드 문장은 「코드로 보면」을 펼쳐야 보인다", async () => {
    const claims = [{ ...CLAIM, text: "토큰은 로그인할 때 만들어진다.", evidence: [], role: "answer" as const }, { ...CLAIM, role: "behavior" as const }];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, claims } }) }));
    renderApp("/answers/t1");
    const lead = await screen.findByRole("region", { name: "짧은 답" });
    expect(lead).toHaveTextContent("토큰은 로그인할 때 만들어진다.");
    const fold = screen.getByRole("button", { name: /코드로 보면/ });
    expect(fold).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("listitem", { name: "2번 주장" })).toBeNull();
    expect(screen.getByRole("button", { name: /근거 묶음/ })).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(fold);
    const code = await screen.findByRole("listitem", { name: "2번 주장" });
    expect(within(code).getByRole("button", { name: "근거 token.ts:1-4 펼치기" })).toBeInTheDocument();
  });

  it("영향 범위 질문: 함께 바꿀 곳·확인할 곳은 답 바로 아래 펼쳐 있고, 기본 동작만 「코드로 보면」에 접힌다", async () => {
    const claims = [
      { ...CLAIM, text: "환자 정보가 접수와 청구서까지 닿는다.", evidence: [], role: "answer" as const },
      { ...CLAIM, text: "`createAuthToken` 마이그레이션도 함께 바꿔야 한다.", role: "change" as const },
      { ...CLAIM, text: "`createAuthToken` 을 읽는 청구서도 확인해야 한다.", role: "check" as const },
      { ...CLAIM, role: "behavior" as const },
    ];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ pack: { ...PACK, intent: "impact" }, answer: { ...ANSWER, claims } }) }));
    renderApp("/answers/t1");
    const change = await screen.findByRole("region", { name: "함께 바꿔야 하는 곳" });
    expect(change).toHaveTextContent("마이그레이션도 함께 바꿔야 한다");
    expect(screen.getByRole("region", { name: "확인해야 하는 곳(깨질 수 있음)" })).toHaveTextContent("청구서도 확인해야 한다");
    expect(screen.queryByRole("region", { name: "영향 없는 것으로 보이는 곳" })).toBeNull();
    const fold = screen.getByRole("button", { name: /코드로 보면/ });
    expect(fold).toHaveAttribute("aria-expanded", "false");
    expect(fold).toHaveTextContent("1");
  });

  it("영향 범위 질문: 영향 없다고 본 곳이 있으면 「영향 없는 것으로 보이는 곳」 구역에 펼쳐 보인다", async () => {
    const claims = [
      { ...CLAIM, text: "환자 정보가 접수까지 닿는다.", evidence: [], role: "answer" as const },
      { ...CLAIM, text: "`createAuthToken` 마이그레이션도 함께 바꿔야 한다.", role: "change" as const },
      { ...CLAIM, text: "`createAuthToken` 과 무관한 통계 화면은 영향이 없어 보인다.", role: "safe" as const },
    ];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ pack: { ...PACK, intent: "impact" }, answer: { ...ANSWER, claims } }) }));
    renderApp("/answers/t1");
    const safe = await screen.findByRole("region", { name: "영향 없는 것으로 보이는 곳" });
    expect(safe).toHaveTextContent("통계 화면은 영향이 없어 보인다");
    expect(screen.getByRole("region", { name: "함께 바꿔야 하는 곳" })).toHaveTextContent("마이그레이션도 함께 바꿔야 한다");
    expect(screen.queryByRole("region", { name: "확인해야 하는 곳(깨질 수 있음)" })).toBeNull();
  });

  it("근거 칩을 누르면 원문이 열린다(폰: 하단 Sheet)", async () => {
    mockApi(routes("S"));
    renderApp("/answers/t1");
    const claim = await codeClaim(1);
    fireEvent.click(within(claim).getByRole("button", { name: "근거 token.ts:1-4 펼치기" }));
    const sheet = await screen.findByRole("dialog", { name: "근거 E1" });
    expect(within(sheet).getByText(/const ttl = 30/)).toBeInTheDocument();
  });

  it("페이지 동작 카드로 저장", async () => {
    const calls = mockApi(routes("S", { "POST /v1/workspaces/ws1/ask/turns/u1/save-card": { card: { id: "c9" }, questions: [{ id: "q1" }] } }));
    renderApp("/answers/t1");
    await article();
    fireEvent.click((await screen.findAllByRole("button", { name: "카드로 저장" }))[0]!);
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/save-card"))).toBe(true));
    expect((await screen.findAllByText(/카드로 저장했어요 · 질문 1개도 물어볼 것에 넣었어요/)).length).toBeGreaterThan(0);
  });

  it("대화 복사는 마크다운을 클립보드에 넣는다", async () => {
    const copy = stubClipboard();
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1/export?format=md": () => ({ body: "# 대화" }) }));
    renderApp("/answers/t1");
    await article();
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "대화 복사" }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith(expect.stringContaining("# 대화")));
  });

  it("대화 삭제는 ⋯ 맨 아래, 확인 창 뒤에 지우고 기능 목록(/)으로", async () => {
    const calls = mockApi(routes("S", { "DELETE /v1/workspaces/ws1/ask/threads/t1": () => ({ status: 200, body: {} }) }));
    renderApp("/answers/t1", <Where />);
    await article();
    expect(screen.queryByRole("button", { name: "질문하기" })).toBeNull();
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "대화 삭제" }));
    const dialog = await screen.findByRole("alertdialog", { name: "대화를 지울까요?" });
    expect(calls.some((c) => c.method === "DELETE")).toBe(false);
    fireEvent.click(within(dialog).getByRole("button", { name: "대화 삭제" }));
    await waitFor(() => expect(calls.some((c) => c.method === "DELETE" && c.url === "/v1/workspaces/ws1/ask/threads/t1")).toBe(true));
    await waitFor(() => expect(where()).toBe("/"));
  });

  it("지운 뒤에는 그 대화를 다시 부르지 않는다 — DELETE 뒤 같은 thread GET 404 가 없다(QA-39)", async () => {
    let gone = false;
    const calls = mockApi(routes("S", {
      "GET /v1/workspaces/ws1/ask/threads/t1": () => (gone ? { status: 404, body: { error: "not found" } } : { body: thread() }),
      "DELETE /v1/workspaces/ws1/ask/threads/t1": () => { gone = true; return { status: 200, body: {} }; },
    }));
    renderApp("/answers/t1", <Where />);
    await article();
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "대화 삭제" }));
    fireEvent.click(within(await screen.findByRole("alertdialog", { name: "대화를 지울까요?" })).getByRole("button", { name: "대화 삭제" }));
    await waitFor(() => expect(where()).toBe("/"));
    const at = calls.findIndex((c) => c.method === "DELETE");
    // 최근 질문 목록(맨 위 묻기 창)은 다시 읽는다(지운 대화가 빠지게)
    await waitFor(() => expect(calls.slice(at + 1).filter((c) => c.method === "GET" && c.url === "/v1/workspaces/ws1/ask/threads").length).toBeGreaterThan(0));
    await act(async () => { await new Promise((r) => setTimeout(r, 50)); });
    expect(calls.slice(at + 1).filter((c) => c.url === "/v1/workspaces/ws1/ask/threads/t1")).toEqual([]);
  });

  it("이어서 묻기: Enter 는 보내기, Shift+Enter 는 줄바꿈 — 단축키 안내 줄은 없다", async () => {
    const calls = mockApi(routes("S"));
    withStream(calls, sseStream());
    renderApp("/answers/t1");
    const box = await screen.findByRole("textbox", { name: "이 대화에 이어서 묻기" });
    expect(screen.queryByText(/Ctrl\+Enter|⌘Enter/)).toBeNull();
    fireEvent.change(box, { target: { value: "주문은 어떻게 저장되나" } });
    fireEvent.keyDown(box, { key: "Enter", shiftKey: true });
    expect(calls.some((c) => c.method === "POST")).toBe(false);
    fireEvent.keyDown(box, { key: "Enter" });
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ question: "주문은 어떻게 저장되나", threadId: "t1" }));
  });
  it("단독판 모름 행은 [복사] 하나만 — 넣기 단추·넣음 표시가 없다(예전에 넣은 모름·저장한 답도)", async () => {
    const two = { ...ANSWER, unknowns: [...(ANSWER.unknowns ?? []), { question: "만료 뒤 처리는?", why: "근거 없음" }] };
    const storedAsked = { answer: two, askedUnknowns: [0] }; // 예전 넣기로 남은 기록(서버는 그대로 보낸다)
    for (const data of [thread({ answer: two }), thread(storedAsked), thread({ answer: two, cardId: "c9" })]) {
      const calls = mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": data }));
      const { unmount } = renderApp("/answers/t1");
      const unknowns = await openUnknowns();
      expect(within(unknowns).getAllByRole("button").map((b) => b.textContent)).toEqual(["복사", "복사"]);
      expect(within(unknowns).queryByText(/물어볼 것에 넣/)).toBeNull();
      expect(calls.some((c) => c.url.includes("/unknowns/"))).toBe(false);
      unmount();
    }
  });

  it("단독판에서도 모름마다 [복사] — 질문 아래 본 근거(파일:줄) · 빠진 것 · 다음에 볼 곳 · 물어볼 사람까지 담는다", async () => {
    const copy = stubClipboard();
    const detailed = {
      question: "주문이 취소되면 출고 요청도 멈추나?", why: "취소 뒤 출고를 멈추는 분기", missing: "취소 뒤 출고를 멈추는 분기",
      evidenceIds: ["E1"], lookNext: ["src/orders/ship.ts", "createShipment"], askWho: [{ name: "dev-a", commits: 2, window: "90d" }],
    };
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, unknowns: [detailed] } }) }));
    renderApp("/answers/t1");
    const unknowns = await openUnknowns();
    fireEvent.click(within(unknowns).getByRole("button", { name: "복사" }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith(
      "주문이 취소되면 출고 요청도 멈추나?\n본 근거: auth/src/auth/token.ts:1-4@a1b2c3d\n빠진 것: 취소 뒤 출고를 멈추는 분기\n다음에 볼 곳: src/orders/ship.ts, createShipment\n물어볼 사람: dev-a (최근 90일 2커밋)"));
  });

  it("영어 답의 모름을 한국어 화면에서 복사하면 줄 이름도 답 언어(영어)", async () => {
    const copy = stubClipboard();
    const en = { question: "Does a cancel stop the shipment?", why: "", missing: "The branch after cancel", lookNext: ["createShipment"], askWho: [{ name: "dev-a", commits: 1, window: "90d" }] };
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, unknowns: [en] } }) }));
    renderApp("/answers/t1");
    const unknowns = await openUnknowns();
    fireEvent.click(within(unknowns).getByRole("button", { name: "복사" }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith("Does a cancel stop the shipment?\nMissing: The branch after cancel\nLook next: createShipment\nWho to ask: dev-a (Last 90 days: 1 commit)"));
  });

  it("모름은 접지 않고 항목마다 굵은 질문 아래 본 근거 · 빠진 것 · 다음에 볼 곳 · 물어볼 사람을 편다", async () => {
    const detailed = {
      question: "주문이 취소되면 출고 요청도 멈추나?", why: "취소 뒤 출고를 멈추는 분기", missing: "취소 뒤 출고를 멈추는 분기",
      evidenceIds: ["E1"], lookNext: ["src/orders/ship.ts", "createShipment"], askWho: [{ name: "dev-a", commits: 2, window: "90d" }],
    };
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, unknowns: [detailed] } }) }));
    renderApp("/answers/t1");
    const unknowns = await openUnknowns();
    const q = within(unknowns).getByText("주문이 취소되면 출고 요청도 멈추나?");
    expect(q.closest("p")).toHaveClass("font-semibold");
    const seen = detail(unknowns, "본 근거");
    expect(detail(unknowns, "빠진 것")).toHaveTextContent("취소 뒤 출고를 멈추는 분기");
    expect(within(detail(unknowns, "다음에 볼 곳")).getByText("src/orders/ship.ts")).toBeInTheDocument();
    expect(within(detail(unknowns, "다음에 볼 곳")).getByText("createShipment")).toBeInTheDocument();
    expect(detail(unknowns, "물어볼 사람")).toHaveTextContent("dev-a");
    expect(detail(unknowns, "물어볼 사람")).toHaveTextContent("2커밋");
    // 본 근거 칩: 답 문장의 근거 칩과 같이 그 자리에 원문을 편다
    const chip = within(seen).getByRole("button", { expanded: false });
    fireEvent.click(chip);
    expect(chip).toHaveAttribute("aria-expanded", "true");
    expect((await screen.findAllByText(/const ttl = 30/)).length).toBeGreaterThan(0);
  });

  it("옛 답의 모름(세부 없음)은 질문과 이유만", async () => {
    mockApi(routes("S"));
    renderApp("/answers/t1");
    const unknowns = await openUnknowns();
    expect(within(unknowns).getByText("토큰은 Redis 에 저장된다 — 맞나요?")).toBeInTheDocument();
    expect(within(unknowns).getByText("검증 실패: 근거 묶음에 없는 id")).toBeInTheDocument();
    expect(within(unknowns).queryByRole("term")).toBeNull();
    expect(unknowns.querySelector("dl")).toBeNull();
  });

  it("AI 꺼짐(근거 묶음만)이면 모름 구역이 없다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, mode: "pack_only", reason: "disabled", claims: [], unknowns: [] } }) }));
    renderApp("/answers/t1");
    await screen.findByRole("status", { name: "AI 꺼짐" });
    expect(screen.queryByRole("region", { name: UNKNOWNS_TITLE })).toBeNull();
  });
});

describe("대화 — Witems(W, 읽기 전용)", () => {
  it("페이지 동작은 대화 복사만, 답 끝에 이유 한 줄, 모름은 [복사]만", async () => {
    const copy = stubClipboard();
    mockApi(routes("W"));
    renderApp("/answers/t1");
    const unknowns = await openUnknowns();
    expect(within(await openPageMenu(0)).getByRole("menuitem", { name: "대화 복사" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "카드로 저장" })).toBeNull();
    expect(screen.queryByRole("menuitem", { name: "대화 삭제", hidden: true })).toBeNull();
    expect(within(unknowns).queryByRole("button", { name: "물어볼 것에 넣기" })).toBeNull();
    fireEvent.click(within(unknowns).getByRole("button", { name: "복사" }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith("토큰은 Redis 에 저장된다 — 맞나요?"));
    expect(screen.getAllByRole("note")).toHaveLength(1);
    expect(screen.getByRole("note")).toHaveTextContent("카드 저장은 맥 단독판에서 해요");
    expect(screen.getByRole("note")).not.toHaveTextContent("물어볼 것");
  });

  it("AI 꺼짐으로 근거 묶음만 온 답이면 Witems 설정 열기", async () => {
    mockApi(routes("W", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, mode: "pack_only", reason: "disabled", claims: [], unknowns: [] } }) }));
    renderApp("/answers/t1");
    const banner = await screen.findByRole("status", { name: "AI 꺼짐" });
    expect(within(banner).getByRole("link", { name: "Witems 설정 열기" })).toHaveAttribute("href", "/settings/ai");
  });
});

describe("묻기 — 영어 화면", () => {
  it("묻기 창·최근 질문·이어서 묻기·AI 꺼짐 배너가 영어", async () => {
    setLang("en");
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads": { threads: [thread()] }, "GET /v1/workspaces/ws1/settings/llm": { provider: "none" } }));
    renderApp("/answers/t1");
    const banner = await screen.findByRole("status", { name: "AI is off" });
    expect(within(banner).getByRole("link", { name: "Turn on AI" })).toHaveAttribute("href", "/settings/ai");
    expect(screen.getByRole("textbox", { name: "Ask a follow-up in this conversation" })).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Write my guess first" })).toBeNull();
    const box = screen.getByRole("searchbox", { name: "Ask anything" });
    fireEvent.focus(box);
    expect(await within(document.getElementById(box.getAttribute("aria-controls")!)!).findByRole("region", { name: "Recent questions" })).toBeInTheDocument();
    expect(banner).toHaveTextContent("AI is off, so only the evidence pack is shown. Turn on AI");
    expect(screen.getByRole("link", { name: "Ask again" })).toBeInTheDocument();
  });
});

describe("묻기 — 끊김·AI 꺼짐·화면 정리(6라운드)", () => {
  it("서버에 닿지 못하면 다른 화면과 같은 오류 상태 + [다시 시도], 누르면 같은 질문을 다시 묻는다", async () => {
    const calls = mockApi(routes("S"));
    const sse = sseStream();
    const inner = globalThis.fetch;
    let down = true;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST" && String(input) === "/v1/workspaces/ws1/ask") {
        calls.push({ method: "POST", url: String(input), body: JSON.parse(String(init.body)) });
        if (down) { throw new TypeError("Failed to fetch"); }
        return sse.response;
      }
      return inner(input, init);
    }));
    renderApp(`/answers?q=${encodeURIComponent("토큰은 어디서 만들어지나")}`, <Where />);
    const retry = await screen.findByRole("button", { name: "다시 시도" });
    expect(screen.getByText("atlas 에 연결하지 못했어요. 실행 중인지 확인한 뒤 다시 시도해 주세요.")).toBeInTheDocument();
    down = false;
    fireEvent.click(retry);
    await waitFor(() => expect(calls.filter((c) => c.method === "POST")).toHaveLength(2));
    expect(calls.filter((c) => c.method === "POST")[1]!.body).toEqual(calls.filter((c) => c.method === "POST")[0]!.body);
    await act(async () => { sse.push("pack", { threadId: "t1", turnId: "u1", pack: PACK }); sse.push("done", { threadId: "t1", turnId: "u1" }); sse.close(); });
    await waitFor(() => expect(where()).toBe("/answers/t1"));
    expect(screen.queryByRole("button", { name: "다시 시도" })).toBeNull();
  });

  it("AI 꺼짐 안내는 마침표로 끝나는 배너 한 번 — 답 안에 같은 말을 다시 쓰지 않는다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, mode: "pack_only", reason: "disabled", claims: [], unknowns: [] } }) }));
    renderApp("/answers/t1");
    const banner = await screen.findByRole("status", { name: "AI 꺼짐" });
    expect(banner).toHaveTextContent("AI 가 꺼져 있어 근거 묶음만 보여 줘요. AI 켜기");
    expect(await article()).toBeInTheDocument();
    expect(screen.queryByText(/AI 공급자가 꺼져 있어/)).toBeNull();
  });

  it("AI 없이(--no-llm) 근거 묶음만 온 답은 배너 없이 답 안의 한 줄로 알린다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, mode: "pack_only", reason: "no_llm", claims: [], unknowns: [] } }) }));
    renderApp("/answers/t1");
    expect(await screen.findByText("AI 없이 근거 묶음만 보여 드려요.")).toBeInTheDocument();
    expect(screen.queryByRole("status", { name: "AI 꺼짐" })).toBeNull();
  });

  it("답 화면의 맨 위 창은 새 질문, 아래 창은 이 대화에 이어서 묻기 — 업무 묶음이 없으면 묶음 숨기기 버튼도 없다", async () => {
    mockApi(routes("S"));
    renderApp("/answers/t1");
    expect(await screen.findByRole("textbox", { name: "이 대화에 이어서 묻기" })).toBeInTheDocument();
    expect(screen.getByRole("searchbox", { name: "무엇이든 묻기" })).toHaveAttribute("placeholder", "새 질문 묻기");
    expect(screen.queryByRole("button", { name: "묶음 숨기기" })).toBeNull();
  });

  it("긴 코드 미리보기는 처음 12줄만 보이고 [전체 N줄 보기]로 펼친다", async () => {
    const quote = Array.from({ length: 20 }, (_, i) => `  line${i + 1}()`).join("\n");
    const first = PACK.items![0]!;
    const long = { ...PACK, items: [{ ...first, evidence: { ...first.evidence, quote } }] };
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ pack: long }) }));
    renderApp("/answers/t1");
    const fold = await openFold("근거 묶음");
    fireEvent.click(within(fold).getByRole("button", { name: /E1/ }));
    const more = within(fold).getByRole("button", { name: "전체 20줄 보기" });
    expect(more.previousElementSibling).toHaveClass("max-h-64");
    fireEvent.click(more);
    expect(more).toHaveAttribute("aria-expanded", "true");
    expect(more).toHaveTextContent("줄여 보기");
    expect(more.previousElementSibling).not.toHaveClass("max-h-64");
  });
});
