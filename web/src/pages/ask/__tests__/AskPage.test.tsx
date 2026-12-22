import { act, fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useLocation, useNavigate } from "react-router-dom";
import { describe, expect, it, vi } from "vitest";
import { setLang } from "@/src/shared/i18n";
import { mockApi, renderApp, type Call } from "@/src/test/api";
import { openPageMenu } from "@/src/test/menu";
import type { Answer, Pack, Thread } from "../api";
import { STEPS_WIDE_WIDTH } from "../AnswerHero";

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

/** 답 아래 탭 줄의 한 탭을 펼친다(이미 펼쳐져 있으면 그대로) — 펼친 칸. */
async function openFold(name: string) {
  const toggle = (await screen.findAllByRole("button", { name: new RegExp(`^${name}`) }))[0]!;
  if (toggle.getAttribute("aria-expanded") === "false") { fireEvent.click(toggle); }
  return screen.findByRole("region", { name });
}

/** 전체 흐름도는 동작 순서 제목 줄의 「도표로 보기」를 눌러 편다 — 그 흐름도. */
async function openFlow() {
  const shown = screen.queryByRole("region", { name: "코드 호출 흐름" });
  if (shown) { return shown; }
  fireEvent.click(await screen.findByRole("button", { name: "도표로 보기" }));
  return screen.findByRole("region", { name: "코드 호출 흐름" });
}

/** 역할이 없는 옛 답의 문장은 「코드로 보면」 안에 있다 — 펼친 뒤 n번 주장. */
async function codeClaim(number: number) {
  const fold = await openFold("자세한 규칙");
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

const UNKNOWNS_TITLE = "담당자에게 물어볼 것";

/** 「담당자에게 물어볼 것」 탭 — 접혀 있다가 누르면 그 목록. */
async function openUnknowns() {
  // 답 아래가 길어지지 않게 접혀 있다 — 개수가 보이는 탭을 눌러 편다
  const toggle = await screen.findByRole("button", { name: new RegExp(`^${UNKNOWNS_TITLE}`) });
  expect(toggle).toHaveAttribute("aria-expanded", "false");
  fireEvent.click(toggle);
  const region = await screen.findByRole("region", { name: UNKNOWNS_TITLE });
  return within(region).getByRole("list", { name: /./ });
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
    expect(within(turn).getByRole("button", { name: /^근거 코드/ })).toHaveAttribute("aria-expanded", "false");
    await act(async () => { sse.push("delta", { index: 0, claim: { ...CLAIM, role: "answer" } }); });
    expect(await within(turn).findByRole("listitem", { name: "1번 주장" })).toHaveTextContent("근거 등급 코드로 확인됨");
    await act(async () => { sse.push("verified", { threadId: "t1", turnId: "u1", answer: { ...ANSWER, claims: [{ ...CLAIM, role: "answer" }] } }); });
    // 근거가 안 맞아 뺀 문장은 접힌 구역 — 펼쳐야 보인다
    fireEvent.click(await within(turn).findByRole("button", { name: /^뺀 문장/ }));
    expect(await within(turn).findByText("검증에서 빠짐 2 (근거 1 · 주장 1)")).toBeInTheDocument();
    expect(within(turn).getByText(/일치 1 \/ 빠뜨림 0 \/ 틀림 1/)).toBeInTheDocument();
    await act(async () => { sse.push("done", { threadId: "t1", turnId: "u1" }); sse.close(); });
    await waitFor(() => expect(where()).toBe("/answers/t1"));
    // 다시 묻지 않는다(주소가 바뀌어도 한 번)
    expect(calls.filter((c) => c.method === "POST")).toHaveLength(1);
  });

  it("처음 답(draft)은 코드를 더 읽는 동안 먼저 보이고(진행: 코드 더 읽는 중), 검증된 최종 답이 오면 바뀐다", async () => {
    const calls = mockApi(routes("S"));
    const sse = sseStream();
    withStream(calls, sse);
    renderApp(`/answers?q=${encodeURIComponent("토큰은 어디서 만들어지나")}`, <Where />);
    const turn = await article();
    const step = () => within(turn).getByRole("status", { name: "진행 상태" }).querySelector("[aria-current=step]")?.textContent;
    await act(async () => { sse.push("pack", { threadId: "t1", turnId: "u1", pack: PACK }); sse.push("status", { phase: "writing" }); });
    await act(async () => { sse.push("draft", { answer: { ...ANSWER, claims: [{ ...CLAIM, role: "answer" }] } }); sse.push("status", { phase: "reading" }); });
    await waitFor(() => expect(step()).toBe("코드 더 읽는 중…"));
    expect(await within(turn).findByRole("listitem", { name: "1번 주장" })).toBeInTheDocument();
    expect(within(turn).queryByRole("listitem", { name: "2번 주장" })).toBeNull();
    await act(async () => { sse.push("verified", { threadId: "t1", turnId: "u1", answer: { ...ANSWER, claims: [{ ...CLAIM, role: "answer" }, { ...CLAIM, role: "answer" }] } }); });
    expect(await within(turn).findByRole("listitem", { name: "2번 주장" })).toBeInTheDocument();
    await act(async () => { sse.push("done", { threadId: "t1", turnId: "u1" }); sse.close(); });
    await waitFor(() => expect(where()).toBe("/answers/t1"));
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

describe("답의 첫 높이(결정 17) — 한 칸: 결론 · 쓰는 곳 표 · 동작 순서", () => {
  const leadThread = (over: Partial<Thread> = {}) => ({
    ...thread({ pack: { ...PACK, flow: { start: "be:POST /orders", label: "POST /orders", steps: [
      { id: "r", kind: "route", label: "POST /orders", source: "be" }, { id: "t", kind: "table", label: "orders", source: "be", parent: "r", op: "insert" },
    ] } } as Pack, answer: { ...ANSWER, claims: [{ ...CLAIM, text: "주문을 넣으면 주문 표에 한 줄이 남는다.", evidence: [], role: "answer" as const }, { ...CLAIM, role: "behavior" as const }] } }),
    ...over,
  });

  it("동작 순서(칸 머리에 「도표로 보기」) · 설명 · 쓰는 곳 표(저장 표) · 관련 기능은 본문 아래 — 옆 레일은 없다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": leadThread(), "GET /v1/workspaces/ws1/features": { features: [ORDERS_FEATURE] } }));
    renderApp("/answers/t1");
    const lead = await screen.findByRole("region", { name: "설명" });
    expect(lead).toHaveTextContent("주문을 넣으면 주문 표에 한 줄이 남는다.");
    expect(screen.queryByRole("complementary")).toBeNull();
    const uses = screen.getByRole("region", { name: "쓰는 곳" });
    expect(within(uses).getByRole("list", { name: "저장 표" })).toHaveTextContent("orders");
    expect(within(uses).getByRole("list", { name: "API" })).toHaveTextContent("POST /orders");
    const order = screen.getByRole("region", { name: "동작 순서" });
    expect(order).toHaveTextContent("POST /orders");
    // 저장 표 이름은 쓰는 곳 표에만(같은 정보를 두 번 그리지 않는다)
    expect(order).not.toHaveTextContent("orders표");
    expect(order).not.toHaveTextContent("저장");
    const context = await screen.findByRole("region", { name: "관련 기능" });
    expect(within(context).getByRole("link", { name: "기능 페이지: 주문" })).toHaveAttribute("href", "/features/orders");
    expect(context).toHaveTextContent("dev-a");
    // 기준 기간·문구는 영향 결과의 "신경 쓸 사람"과 같다(감사 N3)
    expect(context).toHaveTextContent("최근 90일 3커밋");
    expect(context).toHaveTextContent("기록상 담당");
    // 고친 사람이 있으면 기능 전체 커밋 수를 한 번 더 쓰지 않는다(감사 S13)
    expect(context).not.toHaveTextContent("최근 90일 4커밋");
    expect(context.textContent?.match(/최근 90일/g)).toHaveLength(1);
    // 순서: 동작 순서 → 설명 → 쓰는 곳 → 관련 기능(「어떻게 동작하나」가 첫 화면에)
    expect(order.compareDocumentPosition(lead) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(lead.compareDocumentPosition(uses) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(uses.compareDocumentPosition(context) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    // 전체 흐름도는 처음엔 없고, 「도표로 보기」를 누르면 한 번만 그린다
    expect(screen.queryByRole("region", { name: "코드 호출 흐름" })).toBeNull();
    fireEvent.click(within(order).getByRole("button", { name: "도표로 보기" }));
    const chart = screen.getByRole("region", { name: "코드 호출 흐름" });
    expect(screen.getAllByRole("region", { name: "코드 호출 흐름" })).toHaveLength(1);
    // 「도표 접기」는 동작 순서 칸 머리에 하나만 — 도표 안에는 접기 버튼을 그리지 않는다(사진 41 중복)
    expect(within(chart).queryByRole("button", { name: "도표 접기" })).toBeNull();
    // 동작 순서 카드 안 도표에는 「코드 호출 흐름」 제목(h3)을 다시 쓰지 않는다(감사 N-02)
    expect(within(chart).queryByRole("heading")).toBeNull();
    expect(screen.getAllByRole("button", { name: "도표 접기" })).toHaveLength(1);
    // 칸 머리 버튼으로 접으면 도표가 닫히고 버튼은 「도표로 보기」로 돌아온다
    fireEvent.click(within(order).getByRole("button", { name: "도표 접기" }));
    expect(screen.queryByRole("region", { name: "코드 호출 흐름" })).toBeNull();
    expect(within(order).getByRole("button", { name: "도표로 보기" })).toHaveAttribute("aria-expanded", "false");
    // 다시 묻기 안내는 업무 말 답이 있으면 없다
    expect(screen.queryByRole("link", { name: "다시 묻기" })).toBeNull();
  });

  it.each([1200, 700, 320])("넓든 좁든(칸 %ipx) 한 칸 — 옆 레일·면 바꾸기가 없다", async (width) => {
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: width, height: 0, x: 0, y: 0, top: 0, left: 0, right: width, bottom: 0, toJSON: () => ({}) } as DOMRect);
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": leadThread() }));
    renderApp("/answers/t1");
    await screen.findByRole("region", { name: "쓰는 곳" });
    expect(screen.queryByRole("complementary")).toBeNull();
    expect(screen.queryByRole("region", { name: "이 답의 다른 면" })).toBeNull();
    expect(screen.queryByRole("region", { name: "코드 호출 경로" })).toBeNull();
    expect(document.querySelector("article")!.innerHTML).not.toMatch(/grid-cols-\[minmax\(0,1fr\)_16rem\]/);
    spy.mockRestore();
  });

  it("관련 기능을 누르면 같은 칸에서 기능 페이지(기능 페이지에는 묶음 칸이 있다), 뒤로 가면 그 답", async () => {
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
    expect(await screen.findByRole("region", { name: "설명" })).toBeInTheDocument();
  });

  it("답 화면에는 업무 묶음 칸도 묶음 숨기기·보기 버튼도 없다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": leadThread(), "GET /v1/workspaces/ws1/features": { features: [ORDERS_FEATURE], groups: GROUPS } }));
    renderApp("/answers/t1");
    expect(await screen.findByRole("region", { name: "설명" })).toBeInTheDocument();
    expect(screen.queryByRole("navigation", { name: "업무 묶음" })).toBeNull();
    expect(screen.queryByRole("button", { name: /묶음 숨기기|묶음 보기/ })).toBeNull();
  });

  it("업무 말 답이 없는 옛 답: 그 자리에 다시 묻기(같은 질문으로 /answers?q=), 문장은 「코드로 보면」 안", async () => {
    mockApi(routes("S"));
    renderApp("/answers/t1");
    const reask = await screen.findByRole("link", { name: "다시 묻기" });
    expect(reask).toHaveAttribute("href", `/answers?q=${encodeURIComponent("토큰은 어디서 만들어지나")}`);
    expect(screen.getByText("업무 말로 된 요약이 없는 답이에요.")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "설명" })).toBeNull();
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

describe("블록(입력 값 · 막히는 조건) — 한 칸에 모두", () => {
  const C = (text: string, role: "answer" | "behavior" | "condition") => ({ ...CLAIM, text, role });
  const heroThread = () => thread({ answer: { ...ANSWER,
    claims: [C("수금할 때 수금일과 담당자를 넣는다.", "answer"), C("`수금일자` 는 오늘이 기본이다.", "behavior"), C("수금일은 수리일보다 이전이면 막힌다.", "condition")],
    hero: { kind: "fields", items: [
      { label: "수금일", key: "수금일자", detail: "날짜", default: "오늘", rule: "수리일보다 이전 불가", claims: [2, 3] },
      { label: "담당자", detail: "원장·실장", claims: [1] },
      { label: "결제Id", auto: true, claims: [1] },
    ] },
    faces: [{ kind: "checks", items: [{ label: "수리일보다 이전 날짜", detail: "수리일보다 이전 날짜로는 수금할 수 없습니다.", layer: "server", group: "서버가 거부", claims: [3] }] }],
  } });

  it("AI 가 고른 입력 값 표가 설명 아래 주인공 — 행을 누르면 받치는 답 문장, 근거 칩은 서랍", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": heroThread() }));
    renderApp("/answers/t1");
    const hero = await screen.findByRole("region", { name: "입력 값" });
    expect(hero).toHaveTextContent("수금일");
    expect(hero).toHaveTextContent("수금일자");
    expect(hero).toHaveTextContent("자동으로 붙는 값 1");
    const row = within(hero).getByRole("button", { name: /^수금일 수금일자/ });
    expect(within(hero).queryByRole("listitem", { name: "2번 주장" })).toBeNull();
    fireEvent.click(row);
    expect(row).toHaveAttribute("aria-expanded", "true");
    const backing = within(hero).getByRole("list", { name: "“수금일”을 받치는 답 문장" });
    expect(within(backing).getAllByRole("listitem").map((li) => li.getAttribute("aria-label"))).toEqual(["2번 주장", "3번 주장"]);
    fireEvent.click(within(backing).getAllByRole("button", { name: "근거 token.ts:1-4 펼치기" })[0]!);
    expect(await screen.findByRole("dialog", { name: "E1 · token.ts:1-4" })).toBeInTheDocument();
  });

  it("입력 값 표는 창 폭이 아니라 목록 실제 폭으로 — 좁으면 쌓고(칸 머리 숨김), 자동 값 줄은 ▸ | 글 격자", async () => {
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: STEPS_WIDE_WIDTH - 1, height: 0, x: 0, y: 0, top: 0, left: 0, right: STEPS_WIDE_WIDTH - 1, bottom: 0, toJSON: () => ({}) } as DOMRect);
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": heroThread() }));
    renderApp("/answers/t1");
    const hero = await screen.findByRole("region", { name: "입력 값" });
    const list = within(hero).getAllByRole("list")[0]!;
    expect(list.dataset.layout).toBe("narrow");
    expect(list.querySelector('[aria-hidden="true"]')!.className).toContain("hidden");
    const auto = within(hero).getByRole("button", { name: /자동으로 붙는 값 1/ });
    expect(auto.className).toContain("grid-cols-[1rem_minmax(0,1fr)]");
    expect(auto.querySelector("[data-auto-body]")).toHaveTextContent("결제Id");
    // 보내는 이름(한글 코드 이름)은 낱말 단위로 꺾고, 공백 없는 긴 문자열만 넘칠 때 아무 데서나 — break-all 은 「과수금금사용여|부」처럼 글자 중간에서 꺾는다
    const key = within(hero).getByText("수금일자");
    expect(key.className).toContain("break-keep");
    expect(key.className).toContain("[overflow-wrap:anywhere]");
    expect(document.querySelector("article")!.innerHTML).not.toContain("break-all");
    // 보내는 이름은 업무 이름 뒤가 아니라 아래 줄(감사 N-01) — 값 칸이 모자라도 이름 중간에서 꺾이지 않게
    expect(key.className).toContain("block");
    expect(key.className).not.toContain("ml-2");
    spy.mockRestore();
  });

  it("펼친 자리에 위 설명에 이미 보이는 문장은 다시 쓰지 않고 근거 칩만 — 누르면 같은 서랍", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": heroThread() }));
    renderApp("/answers/t1");
    const hero = await screen.findByRole("region", { name: "입력 값" });
    fireEvent.click(within(hero).getByRole("button", { name: /^담당자/ }));
    const chips = within(hero).getByRole("group", { name: "“담당자”을 받치는 답 문장" });
    expect(hero).not.toHaveTextContent("수금할 때 수금일과 담당자를 넣는다.");
    expect(within(hero).queryByRole("listitem", { name: "1번 주장" })).toBeNull();
    fireEvent.click(within(chips).getByRole("button", { name: "근거 token.ts:1-4 펼치기" }));
    expect(await screen.findByRole("dialog", { name: "E1 · token.ts:1-4" })).toBeInTheDocument();
  });

  it("목록 값의 요소 칸(코드에서 읽은 하위 줄)은 「코드에서 읽음」 — 펴면 문장 대신 읽은 코드의 근거 칩", async () => {
    const t = heroThread();
    t.turns![0]!.answer!.hero!.items.splice(2, 0, { label: "결제 목록", key: "결제목록", detail: "목록", claims: [1] }, { label: "결제수단", key: "결제수단", detail: "string", sub: true, ref: "E1", claims: [] });
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": t }));
    renderApp("/answers/t1");
    const hero = await screen.findByRole("region", { name: "입력 값" });
    fireEvent.click(within(hero).getByRole("button", { name: /^결제 목록/ }));
    const sub = within(hero).getByRole("button", { name: /^결제수단 코드에서 읽음/ });
    // 보내는 이름이 업무 이름과 같으면(띄어쓰기만 다름 포함) 아래 줄에 다시 쓰지 않는다 — 다르면 그대로
    expect(sub.querySelector("[data-field-key]")).toBeNull();
    expect(within(hero).getByRole("button", { name: /^결제 목록/ }).querySelector("[data-field-key]")).toBeNull();
    expect(within(hero).getByText("수금일자")).toHaveAttribute("data-field-key");
    fireEvent.click(sub);
    const chips = within(hero).getByRole("group", { name: "“결제수단”을 받치는 답 문장" });
    expect(hero).not.toHaveTextContent("이 호출을 인용한 답 문장이 없어요.");
    fireEvent.click(within(chips).getByRole("button", { name: "근거 token.ts:1-4 펼치기" }));
    expect(await screen.findByRole("dialog", { name: "E1 · token.ts:1-4" })).toBeInTheDocument();
  });

  it("다른 면도 주인공 아래에 그대로 보인다(면 바꾸기 없음) — 막히는 조건 행을 펼치면 받치는 문장이 그 행 바로 아래", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": heroThread() }));
    renderApp("/answers/t1");
    const fields = await screen.findByRole("region", { name: "입력 값" });
    const checks = screen.getByRole("region", { name: "막히는 경우" });
    expect(screen.queryByRole("region", { name: "이 답의 다른 면" })).toBeNull();
    expect(fields.compareDocumentPosition(checks) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    expect(checks).toHaveTextContent("수리일보다 이전 날짜로는 수금할 수 없습니다.");
    const row = within(checks).getByRole("button", { name: /^수리일보다 이전 날짜/ });
    fireEvent.click(row);
    const backing = within(checks).getByRole("list", { name: "“수리일보다 이전 날짜”을 받치는 답 문장" });
    expect(row.nextElementSibling).toContainElement(backing);
  });

  it("주인공이 없는 옛 답은 설명만 — 블록·쓰는 곳·동작 순서가 없다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, claims: [C("토큰을 만든다.", "answer")] } }) }));
    renderApp("/answers/t1");
    expect(await screen.findByRole("region", { name: "설명" })).toHaveTextContent("토큰을 만든다.");
    expect(document.querySelector("[data-hero]")).toBeNull();
    expect(screen.queryByRole("region", { name: "쓰는 곳" })).toBeNull();
    expect(screen.queryByRole("region", { name: "동작 순서" })).toBeNull();
  });
});

describe("기능 답 — 결론 · 쓰는 곳 전체표 · 동작 순서 하나", () => {
  const C = (text: string, role: "answer" | "behavior" | "condition", refs = ["E1"]) => ({ ...CLAIM, text, role, evidence: refs.map((ref) => ({ ...CLAIM.evidence[0]!, ref })) });
  const step = (id: string, kind: string, label: string, extra: object = {}) => ({ id, kind, label, source: "be", ...extra });
  const FLOW = {
    start: "be:POST /v2/receipts", label: "POST /v2/receipts", more: 0,
    steps: [
      step("s", "screen", "ShopOrderPaymentCheckOut.vue", { caller: true, ref: "E1", sub: "apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue:128", source: "fe" }),
      step("c", "screen", "desk.ts", { parent: "s", caller: true, sub: "apps/erp/src/apis/desk.ts:413", source: "fe" }),
      step("r", "route", "POST /v2/receipts"),
      step("f", "function", "ReceiptsServiceV2.createReceipts", { parent: "r", sub: "src/desk/services/v2/receipts.ts:49" }),
      step("g", "function", "lockChartForPrepaid", { parent: "f", sub: "src/desk/services/prepaid.ts:134" }),
      step("t1", "table", "수금상세", { parent: "f", op: "insert" }),
      step("t2", "table", "차트", { parent: "g", op: "select" }),
    ],
  };
  const featureThread = (over: { flow?: object | null; answer?: Partial<Answer> } = {}) => thread({
    pack: { ...PACK, flow: over.flow === null ? undefined : { ...FLOW, ...(over.flow ?? {}) } } as Pack,
    answer: { ...ANSWER,
      claims: [C("수금 화면에서 값을 넣어 보내면 서버가 수금을 기록한다.", "answer"), C("`lockChartForPrepaid` 가 차트를 잠근다.", "behavior")],
      names: { E1: "원무 수금 패널" },
      conclusion: { text: "수금 화면에서 값을 넣어 보내면 서버가 수금을 기록합니다.", claims: [1] },
      hero: { kind: "fields", items: [{ label: "수금일", key: "수금일자", claims: [1] }] },
      faces: [{ kind: "steps", items: [
        { label: "수금 화면에서 값 입력", detail: "수금일·금액 입력", layer: "screen", key: "ShopOrderPaymentCheckOut.vue", claims: [1] },
        { label: "요청 보냄", layer: "api", key: "postReceiptV2", claims: [1] },
        { label: "차트 잠금", layer: "process", key: "lockChartForPrepaid", claims: [2] },
      ] }],
      ...over.answer,
    },
  });

  it("결론 → 주 블록(답 데이터 hero: 입력 값) → 동작 순서(AI 동작 단계) → 설명 → 쓰는 곳(업무 이름 먼저, 코드 경로는 작게 줄바꿈) — 레일은 없다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread() }));
    renderApp("/answers/t1");
    const summary = await screen.findByRole("region", { name: "결론" });
    expect(summary).toHaveTextContent("수금 화면에서 값을 넣어 보내면 서버가 수금을 기록합니다.");
    const uses = screen.getByRole("region", { name: "쓰는 곳" });
    expect(uses.querySelectorAll("dt").length).toBe(6);
    const screenList = within(uses).getByRole("list", { name: "화면" });
    const name = within(screenList).getByRole("button", { name: "원무 수금 패널" });
    // 이름과 경로는 한 덩어리 버튼 — 경로가 이름 바로 아래 줄
    const path = name.querySelector("code")!;
    expect(path.textContent).toBe("apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue");
    expect(path.querySelectorAll("wbr").length).toBeGreaterThan(0);
    // 업무 이름이 없어 파일 이름(desk)으로 대신한 줄은 경로를 폴더까지만 — 파일 이름을 되풀이하지 않는다
    expect(within(uses).getByRole("list", { name: "요청 코드" })).toHaveTextContent(/^deskapps\/erp\/src\/apis\/$/);
    expect(within(uses).getByRole("list", { name: "서버" })).toHaveTextContent("lockChartForPrepaidsrc/desk/services/prepaid.ts");
    expect(within(uses).getByRole("list", { name: "저장 표" })).toHaveTextContent("수금상세");
    expect(within(uses).getByRole("list", { name: "읽기만 표" })).toHaveTextContent("차트");
    const order = screen.getByRole("region", { name: "동작 순서" });
    expect(within(order).getAllByRole("listitem")).toHaveLength(3);
    // 쓰는 곳에 이미 보이는 코드 이름은 동작 순서에 다시 쓰지 않고, 없는 것(postReceiptV2)만
    expect(order).toHaveTextContent("postReceiptV2");
    expect(order).not.toHaveTextContent("lockChartForPrepaid");
    expect(order).not.toHaveTextContent("ShopOrderPaymentCheckOut.vue");
    // 동작 단계는 동작 순서 한 곳에만 — 아래 블록으로 다시 그리지 않는다
    expect(document.querySelector('[data-hero="steps"]')).toBeNull();
    const fields = screen.getByRole("region", { name: "입력 값" });
    const lead = screen.getByRole("region", { name: "설명" });
    for (const [x, y] of [[summary, fields], [fields, order], [order, lead], [lead, uses]] as const) {
      expect(x.compareDocumentPosition(y) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
    expect(screen.queryByRole("complementary")).toBeNull();
  });

  it("동작 경로가 있으면 동작 순서 자리를 맡고, AI 동작 단계·막히는 경우 블록과 쓰는 곳 표에서 겹치는 것을 걷어낸다", async () => {
    const path = [
      { kind: "press", layer: "screen", title: "ShopOrderPaymentCheckOut.vue", loc: { source: "fe", path: "apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue", line: 751 }, code: "await uploadPaymentData(payload)" },
      { kind: "pass", layer: "client", title: "postReceiptV2", step: "c", loc: { source: "fe", path: "apps/erp/src/apis/desk.ts", line: 415 }, code: "api.post(", ref: "E1" },
      { kind: "pass", layer: "route", title: "POST /v2/receipts", step: "r", loc: { source: "be", path: "src/desk/routes/v2/receipts.ts", line: 16 } },
      { kind: "pass", layer: "function", title: "ReceiptsServiceV2.createReceipts", step: "f", loc: { source: "be", path: "src/desk/services/v2/receipts.ts", line: 55 },
        conds: [{ kind: "throw", when: { line: 84, code: "if (!차트) {" }, then: { line: 85, code: "throw new InvalidParameterError({ reason: '차트 정보가 존재하지 않습니다.' })" }, message: "차트 정보가 존재하지 않습니다.", ref: "E1" }],
        writes: [{ table: "수금상세", op: "insert", columns: ["수금_pk"], line: 782 }] },
    ];
    const faces = [
      { kind: "steps", items: [{ label: "요청 보냄", layer: "api", key: "postReceiptV2", claims: [1] }] },
      { kind: "checks", items: [{ label: "차트가 없으면", detail: "차트 정보가 존재하지 않습니다.", layer: "server", group: "서버가 거부", claims: [1] }] },
    ];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({ flow: { path }, answer: { faces: faces as Answer["faces"] } }) }));
    renderApp("/answers/t1");
    const card = await screen.findByRole("region", { name: "동작 경로" });
    expect(within(card).getByRole("list", { name: "동작 경로" }).children).toHaveLength(4);
    expect(within(card).getByRole("region", { name: "검사·거부 · ReceiptsServiceV2.createReceipts" })).toHaveTextContent("차트 정보가 존재하지 않습니다.");
    // 같은 정보를 두 번 보이지 않는다: 동작 순서·AI 동작 단계·막히는 경우 블록이 없다
    expect(screen.queryByRole("region", { name: "동작 순서" })).toBeNull();
    expect(document.querySelector('[data-hero="steps"]')).toBeNull();
    expect(document.querySelector('[data-hero="checks"]')).toBeNull();
    expect(screen.getByRole("region", { name: "입력 값" })).toBeInTheDocument();
    // 쓰는 곳 표에는 경로에 없는 것만(다른 서버 함수·읽기만 표)
    const uses = screen.getByRole("region", { name: "쓰는 곳" });
    expect(within(uses).queryByRole("list", { name: "화면" })).toBeNull();
    expect(within(uses).queryByRole("list", { name: "요청 코드" })).toBeNull();
    expect(within(uses).queryByRole("list", { name: "API" })).toBeNull();
    expect(within(uses).queryByRole("list", { name: "저장 표" })).toBeNull();
    expect(within(uses).getByRole("list", { name: "서버" })).toHaveTextContent("lockChartForPrepaid");
    expect(within(uses).getByRole("list", { name: "읽기만 표" })).toHaveTextContent("차트");
    // 결론 → 입력 값(주 블록) → 동작 경로 → 설명
    const order = [screen.getByRole("region", { name: "결론" }), screen.getByRole("region", { name: "입력 값" }), card, screen.getByRole("region", { name: "설명" })];
    for (let i = 1; i < order.length; i++) {
      expect(order[i - 1]!.compareDocumentPosition(order[i]!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    }
    // 조건 줄을 누르면 그 줄을 든 근거 서랍
    fireEvent.click(within(card).getByRole("button", { name: "src/desk/services/v2/receipts.ts:85 코드 보기" }));
    expect(await screen.findByRole("dialog", { name: "E1 · token.ts:1-4" })).toBeInTheDocument();
  });

  it("AI 가 꺼져 근거 묶음만 온 답에도 동작 경로는 보인다(정적 분석)", async () => {
    const path = [{ kind: "pass", layer: "route", title: "POST /v2/receipts", loc: { source: "be", path: "src/desk/routes/v2/receipts.ts", line: 16 } }];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({ flow: { path }, answer: { mode: "pack_only", reason: "no_llm", claims: [], hero: null, faces: null, conclusion: null } }) }));
    renderApp("/answers/t1");
    const card = await screen.findByRole("region", { name: "동작 경로" });
    expect(card).toHaveTextContent("POST /v2/receipts");
    expect(within(card).queryByRole("button", { name: "도표로 보기" })).toBeNull();
  });

  it("쓰는 곳의 업무 이름을 누르면 그 코드의 근거 서랍이 열린다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread() }));
    renderApp("/answers/t1");
    const uses = await screen.findByRole("region", { name: "쓰는 곳" });
    fireEvent.click(within(uses).getByRole("button", { name: "원무 수금 패널" }));
    expect(await screen.findByRole("dialog", { name: "E1 · token.ts:1-4" })).toBeInTheDocument();
  });

  it("동작 순서: 펼쳐지는 행에만 ▸, 안 펼쳐지는 행은 같은 자리를 빈 칸으로(정렬 유지)", async () => {
    const faces = [{ kind: "steps" as const, items: [
      { label: "수금 화면에서 값 입력", layer: "screen", claims: [1] },
      { label: "요청 보냄", layer: "api", key: "postReceiptV2", claims: [] },
    ] }];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({ answer: { faces } }) }));
    renderApp("/answers/t1");
    const order = await screen.findByRole("region", { name: "동작 순서" });
    const rows = within(order).getAllByRole("listitem");
    for (const li of rows) {
      const button = li.querySelector("button[aria-expanded]");
      const first = (button ?? li.firstElementChild!).firstElementChild!;
      expect(first.getAttribute("aria-hidden")).toBe("true");
      expect(first.textContent).toBe(button ? "▸" : "");
      expect(first.className).toContain("w-4");
    }
    expect(rows.map((li) => Boolean(li.querySelector("button[aria-expanded]")))).toEqual([true, false]);
    const can = rows.map((li) => li.querySelector("button[aria-expanded]")).find(Boolean)!;
    fireEvent.click(can);
    expect(can.firstElementChild!.textContent).toBe("▾");
  });

  it("AI 동작 단계가 없으면 동작 순서는 호출 사슬에서 답에 나온 단계(업무 이름 먼저)", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({ answer: { faces: null } }) }));
    renderApp("/answers/t1");
    const order = await screen.findByRole("region", { name: "동작 순서" });
    expect(order).toHaveTextContent("원무 수금 패널");
    expect(order).toHaveTextContent("POST /v2/receipts");
  });

  it("입력 화면 여러 개(flow.screens): 쓰는 곳 화면 층에 대표 먼저 + 여는 곳, 동작 순서 첫 화면 단계에 「또는 …」", async () => {
    const screens = [
      { label: "ShopOrderPaymentCheckOut.vue", sub: "apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue:128", source: "fe", ref: "E1", main: true, entries: ["apps/erp/src/components/PaymentColumn.vue"] },
      { label: "MemberInfoReceiptContainer.vue", sub: "apps/erp/src/components/patient-info/MemberInfoReceiptContainer.vue:107", source: "fe", ref: "E13" },
    ];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({ flow: { screens }, answer: { names: { E1: "원무 수금 패널", E13: "환자 정보 수금 탭" } } }) }));
    renderApp("/answers/t1");
    const list = within(await screen.findByRole("region", { name: "쓰는 곳" })).getByRole("list", { name: "화면" });
    const items = within(list).getAllByRole("listitem");
    expect(items).toHaveLength(2);
    expect(items[0]).toHaveTextContent("원무 수금 패널");
    expect(items[0]).toHaveTextContent("여는 곳 PaymentColumn");
    expect(items[1]).toHaveTextContent("환자 정보 수금 탭apps/erp/src/components/patient-info/MemberInfoReceiptContainer.vue");
    const first = within(screen.getByRole("region", { name: "동작 순서" })).getAllByRole("listitem")[0]!;
    expect(first).toHaveTextContent("또는 환자 정보 수금 탭");
    // 업무 이름이 있는 대체 화면은 글자 그대로, 파일 이름뿐이면 쓰는 곳처럼 font-mono 보조색
    expect(first.querySelector('[data-alt="biz"]')!.className).not.toContain("font-mono");
  });

  it("「또는 …」의 대체 화면이 업무 이름 없이 파일 이름뿐이면 font-mono 보조색(쓰는 곳과 같은 모양, 감사 N-04)", async () => {
    const screens = [
      { label: "ShopOrderPaymentCheckOut.vue", sub: "apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue:128", source: "fe", ref: "E1", main: true },
      { label: "MemberInfoReceiptContainer.vue", sub: "apps/erp/src/components/patient-info/MemberInfoReceiptContainer.vue:107", source: "fe", ref: "E13" },
    ];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({ flow: { screens }, answer: { names: { E1: "원무 수금 패널" } } }) }));
    renderApp("/answers/t1");
    const first = within(await screen.findByRole("region", { name: "동작 순서" })).getAllByRole("listitem")[0]!;
    const alt = first.querySelector('[data-alt="file"]')!;
    expect(alt.className).toContain("font-mono");
    expect(alt.className).toContain("text-fg-secondary");
  });

  it("리포트 칸: 바깥 큰 테두리 없이 결론은 맨 위 요약 띠, 나머지 덩어리는 칸마다 제목 머리", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({}) }));
    renderApp("/answers/t1");
    const summary = await screen.findByRole("region", { name: "결론" });
    const article = summary.closest("article")!;
    expect(article.className).not.toMatch(/\bborder\b/);
    // 결론 띠는 칸 머리(h3)가 없고, 강조색 없이 중립(왼쪽 굵은 fg 선 + 칸 면) — accent 는 「고른 것」으로 읽힌다
    expect(within(summary).queryByRole("heading")).toBeNull();
    expect(summary.className).toContain("border-l-4");
    expect(summary.className).toContain("border-l-fg");
    expect(summary.className).toContain("bg-canvas-elevated");
    expect(summary.className).not.toMatch(/accent/);
    // 칸 제목 뒤 개수는 흐린 숫자 — 칸 이름(aria-label)은 제목만
    const fields = within(article).getByRole("region", { name: "입력 값" });
    const head = within(fields).getAllByRole("heading", { level: 3 })[0]!;
    expect(head.textContent).toMatch(/^입력 값\d+$/);
    expect(head.querySelector("span")!.className).toContain("text-fg-muted");
    const cards = ["쓰는 곳", "설명", "동작 순서"].map((name) => within(article).getByRole("region", { name }));
    for (const card of cards) {
      expect(card.className).toMatch(/\bborder\b/);
      expect(within(card).getAllByRole("heading", { level: 3 })[0]!.closest("header")).not.toBeNull();
    }
    // 칸끼리 서로 담기지 않고 나란히 쌓인다
    expect(cards.every((c) => c.parentElement === article)).toBe(true);
  });

  it("호출 사슬이 없는 옛 답: 쓰는 곳 표·동작 순서 없이 나머지 그대로(동작 단계는 블록으로)", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": featureThread({ flow: null, answer: { conclusion: null } }) }));
    renderApp("/answers/t1");
    expect(await screen.findByRole("region", { name: "설명" })).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "쓰는 곳" })).toBeNull();
    expect(screen.queryByRole("region", { name: "동작 순서" })).toBeNull();
    expect(screen.queryByRole("region", { name: "결론" })).toBeNull();
    expect(screen.getByRole("region", { name: "입력 값" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "동작 단계" })).toHaveTextContent("lockChartForPrepaid");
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

  it("업무 이름이 있으면 상자에 그 이름을 먼저, 코드 이름은 그 아래 — 흐름 밖 근거 번호의 이름은 쓰지 않는다", async () => {
    const named = thread({ pack: { ...PACK, flow: FLOW } as Pack, answer: { ...ANSWER, claims: [{ ...CLAIM, role: "answer" }], names: { E1: "주문 저장" } } });
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": named }));
    renderApp("/answers/t1");
    const flow = await openFlow();
    const biz = flow.querySelectorAll("[data-flow-biz]");
    // E1 을 가진 단계는 둘(호출하는 화면 파일 · 서비스 함수) — 같은 이름은 처음 나온 상자에만
    expect([...biz].map((b) => b.textContent)).toEqual(["주문 저장"]);
    const box = biz[0]!.closest("button")!;
    expect(biz[0]!.compareDocumentPosition(box.querySelector("[data-flow-name]")!) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
    const later = [...flow.querySelectorAll("button")].find((x) => x.querySelector("[data-flow-name]")?.textContent?.includes("create"))!;
    expect(later.querySelector("[data-flow-biz]")).toBeNull();
  });

  it("층 4줄 위에 상자, 저장소를 건너는 화살표에 이름표, 표 읽기·쓰기 이름표, 표가 많으면 접는다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": flowThread() }));
    renderApp("/answers/t1");
    const flow = await openFlow();
    for (const lane of ["화면", "API", "서버", "저장"]) { expect(within(flow).getAllByText(lane).length).toBeGreaterThan(0); }
    expect(within(flow).getByText("→ be")).toBeInTheDocument();
    expect(within(flow).getByText("쓰기")).toBeInTheDocument();
    expect(within(flow).getAllByText("읽기")).toHaveLength(2);
    expect(within(flow).queryByText("coupons")).toBeNull();
    fireEvent.click(within(flow).getByRole("button", { name: "표 3개 더" }));
    expect(await within(flow).findByText("coupons")).toBeInTheDocument();
    expect(within(flow).getAllByText("읽기")).toHaveLength(5);
    // 흐름도는 동작 순서 칸 안, 설명 칸보다 위 — 답 안 놓인 칸 폭(화면 밖으로 튀어나가는 브레이크아웃 없음)
    const lead = screen.getByRole("region", { name: "설명" });
    expect(screen.getByRole("region", { name: "동작 순서" }).contains(flow)).toBe(true);
    expect(flow.compareDocumentPosition(lead) & Node.DOCUMENT_POSITION_FOLLOWING).toBeTruthy();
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
    expect(within(flow).queryByRole("link", { name: /그리지 않은 호출 2개/ })).toBeNull();
    expect(within(flow).getByText(/그리지 않은 호출 2개/)).toBeInTheDocument();
  });
});

describe("대화 — 단독판(S)", () => {
  it("업무 말 답이 먼저 보이고, 코드 문장은 「코드로 보면」을 펼쳐야 보인다", async () => {
    const claims = [{ ...CLAIM, text: "토큰은 로그인할 때 만들어진다.", evidence: [], role: "answer" as const }, { ...CLAIM, role: "behavior" as const }];
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, claims } }) }));
    renderApp("/answers/t1");
    const lead = await screen.findByRole("region", { name: "설명" });
    expect(lead).toHaveTextContent("토큰은 로그인할 때 만들어진다.");
    const fold = screen.getByRole("button", { name: /^자세한 규칙/ });
    expect(fold).toHaveAttribute("aria-expanded", "false");
    expect(screen.queryByRole("listitem", { name: "2번 주장" })).toBeNull();
    expect(screen.getByRole("button", { name: /^근거 코드/ })).toHaveAttribute("aria-expanded", "false");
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
    const fold = screen.getByRole("button", { name: /^자세한 규칙/ });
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

  it("근거 칩을 누르면 서랍(넓은 화면은 오른쪽, 폰은 하단 Sheet)에 원문과 이 근거를 쓴 답 문장 번호", async () => {
    mockApi(routes("S"));
    renderApp("/answers/t1");
    const claim = await codeClaim(1);
    fireEvent.click(within(claim).getByRole("button", { name: "근거 token.ts:1-4 펼치기" }));
    const sheet = await screen.findByRole("dialog", { name: "E1 · token.ts:1-4" });
    expect(within(sheet).getByText(/const ttl = 30/)).toBeInTheDocument();
    expect(sheet).toHaveTextContent("이 근거를 쓴 답 문장 1개 (#1)");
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
    // 한 줄 묻기 칸은 split 화면에서도 768(atlas-oneline, 정책 20 §7 개정 5)
    expect(box.closest("form")).toHaveClass("atlas-oneline");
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
      "주문이 취소되면 출고 요청도 멈추나?\n본 근거: auth/src/auth/token.ts:1-4@a1b2c3d\n못 찾은 것: 취소 뒤 출고를 멈추는 분기\n다음에 볼 곳: src/orders/ship.ts, createShipment\n물어볼 사람: dev-a (최근 90일 2커밋)"));
  });

  it("영어 답의 모름을 한국어 화면에서 복사하면 줄 이름도 답 언어(영어)", async () => {
    const copy = stubClipboard();
    const en = { question: "Does a cancel stop the shipment?", why: "", missing: "The branch after cancel", lookNext: ["createShipment"], askWho: [{ name: "dev-a", commits: 1, window: "90d" }] };
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, unknowns: [en] } }) }));
    renderApp("/answers/t1");
    const unknowns = await openUnknowns();
    fireEvent.click(within(unknowns).getByRole("button", { name: "복사" }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith("Does a cancel stop the shipment?\nNot found: The branch after cancel\nLook next: createShipment\nWho to ask: dev-a (Last 90 days: 1 commit)"));
  });

  it("모름은 접혀 있고 펴면 항목마다 굵은 질문 아래 본 근거 · 빠진 것 · 다음에 볼 곳 · 물어볼 사람을 편다", async () => {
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
    expect(detail(unknowns, "못 찾은 것")).toHaveTextContent("취소 뒤 출고를 멈추는 분기");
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
  it("이어서 묻기·AI 꺼짐 배너·다시 묻기가 영어(대화 화면에는 위 묻기 창이 없다)", async () => {
    setLang("en");
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads": { threads: [thread()] }, "GET /v1/workspaces/ws1/settings/llm": { provider: "none" } }));
    renderApp("/answers/t1");
    const banner = await screen.findByRole("status", { name: "AI is off" });
    expect(within(banner).getByRole("link", { name: "Turn on AI" })).toHaveAttribute("href", "/settings/ai");
    expect(screen.getByRole("textbox", { name: "Ask a follow-up in this conversation" })).toBeInTheDocument();
    expect(screen.queryByRole("checkbox", { name: "Write my guess first" })).toBeNull();
    expect(banner).toHaveTextContent("AI is off, so only the evidence pack is shown. Turn on AI");
    expect(screen.getByRole("link", { name: "Ask again" })).toBeInTheDocument();
    expect(screen.queryByRole("searchbox", { name: "Ask anything" })).toBeNull();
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

  it("AI 가 답을 쓰지 못해 저장된 차례(mode error)는 서버 문구 + [다시 시도], 누르면 같은 질문을 그 차례 대신으로 다시 묻는다", async () => {
    const BUSY = "AI 요청이 몰려 답을 쓰지 못했어요. 잠시 뒤 다시 시도해 주세요.";
    let fixed = false;
    const calls = mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": () => ({ body: fixed ? thread({ id: "u2" }) : thread({ answer: { ...ANSWER, mode: "error", reason: BUSY, claims: [], unknowns: [] } }) }) }));
    const sse = sseStream();
    withStream(calls, sse);
    renderApp("/answers/t1");
    const retry = await screen.findByRole("button", { name: "다시 시도" });
    expect(screen.getByText(BUSY)).toBeInTheDocument();
    expect(screen.queryByText(/HTTP|queue_full/)).toBeNull();
    fireEvent.click(retry);
    await waitFor(() => expect(calls.filter((c) => c.method === "POST")).toHaveLength(1));
    expect(calls.filter((c) => c.method === "POST")[0]!.body).toEqual({ question: "토큰은 어디서 만들어지나", prediction: "createAuthToken 에서 60", threadId: "t1", retryOf: "u1" });
    // 다시 묻는 동안 실패한 차례는 감춘다(같은 질문이 두 번 보이지 않게)
    expect(screen.queryByText(BUSY)).toBeNull();
    fixed = true;
    await act(async () => { sse.push("pack", { threadId: "t1", turnId: "u2", pack: PACK }); sse.push("verified", { threadId: "t1", turnId: "u2", answer: ANSWER, pack: PACK }); sse.push("done", { threadId: "t1", turnId: "u2" }); sse.close(); });
    await waitFor(() => expect(screen.queryByRole("button", { name: "다시 시도" })).toBeNull());
    expect(screen.getAllByRole("article")).toHaveLength(1);
    expect(screen.queryByText(BUSY)).toBeNull();
  });

  it("가운데 실패 차례를 다시 물으면 새 답이 그 자리에서 흐르고, 그동안 다른 실패 차례의 [다시 시도] 는 잠긴다", async () => {
    const LIMIT = "AI 사용 한도에 걸려 답을 쓰지 못했어요. 한국 시각 12월 14일 오후 9시부터 다시 쓸 수 있어요.";
    const failed = { ...ANSWER, mode: "error" as const, reason: LIMIT, claims: [], unknowns: [] };
    const base = thread().turns![0]!;
    const turns = [
      base,
      { ...base, id: "u2", question: "견적할 때 약 용량이랑 일수는 어디에 저장돼?", prediction: undefined, answer: failed, createdAt: "2026-11-26T00:01:00Z" },
      { ...base, id: "u3", question: "환불은 어디서 처리돼?", prediction: undefined, answer: failed, createdAt: "2026-11-26T00:02:00Z" },
    ];
    const calls = mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": { ...thread(), turnCount: 3, turns } }));
    const sse = sseStream();
    withStream(calls, sse);
    renderApp("/answers/t1");
    await waitFor(() => expect(screen.getAllByRole("button", { name: "다시 시도" })).toHaveLength(2));
    expect(screen.getAllByText(LIMIT)).toHaveLength(2);
    fireEvent.click(screen.getAllByRole("button", { name: "다시 시도" })[0]!);
    await waitFor(() => expect(calls.filter((c) => c.method === "POST")).toHaveLength(1));
    expect(calls.filter((c) => c.method === "POST")[0]!.body).toEqual({ question: "견적할 때 약 용량이랑 일수는 어디에 저장돼?", threadId: "t1", retryOf: "u2" });
    await act(async () => { sse.push("status", { phase: "searching" }); });
    const articles = screen.getAllByRole("article");
    expect(articles).toHaveLength(3);
    expect(within(articles[1]!).getByRole("status", { name: "진행 상태" })).toBeInTheDocument();
    expect(within(articles[2]!).getByRole("button", { name: "다시 시도" })).toBeDisabled();
    await act(async () => { sse.close(); });
  });

  it("다른 창이 먼저 같은 차례를 다시 묻는 중이면(409) 그 안내를 알리고 실패 차례와 [다시 시도] 를 그대로 둔다", async () => {
    const BUSY = "AI 요청이 몰려 답을 쓰지 못했어요. 잠시 뒤 다시 시도해 주세요.";
    const HELD = "이 질문은 다른 창에서 이미 다시 묻고 있어요. 잠시 뒤 다시 열면 답이 보여요.";
    const calls = mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, mode: "error", reason: BUSY, claims: [], unknowns: [] } }) }));
    const inner = globalThis.fetch;
    vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
      if (init?.method === "POST" && String(input) === "/v1/workspaces/ws1/ask") {
        calls.push({ method: "POST", url: String(input), body: JSON.parse(String(init.body)) });
        return new Response(JSON.stringify({ error: { code: "CONFLICT", message: HELD } }), { status: 409, headers: { "Content-Type": "application/json" } });
      }
      return inner(input, init);
    }));
    renderApp("/answers/t1");
    fireEvent.click(await screen.findByRole("button", { name: "다시 시도" }));
    expect(await screen.findByText(HELD)).toBeInTheDocument();
    expect(screen.getByText(BUSY)).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "다시 시도" })).toBeEnabled();
    expect(screen.getAllByRole("article")).toHaveLength(1);
  });

  it("까닭 없이 저장된 실패 차례는 제목과 같은 말을 두 번 쓰지 않고 기본 안내를 둔다", async () => {
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ answer: { ...ANSWER, mode: "error", reason: "", claims: [], unknowns: [] } }) }));
    renderApp("/answers/t1");
    expect(await screen.findByRole("button", { name: "다시 시도" })).toBeInTheDocument();
    expect(screen.getAllByText("답을 만들지 못했어요.")).toHaveLength(1);
    expect(screen.getByText("잠시 뒤 다시 해 보세요.")).toBeInTheDocument();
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

  it("대화 화면의 묻는 창은 아래 「이 대화에 이어서 묻기」 하나 — 위 묻기 창이 없고, 업무 묶음이 없으면 묶음 숨기기 버튼도 없다", async () => {
    mockApi(routes("S"));
    renderApp("/answers/t1");
    expect(await screen.findByRole("textbox", { name: "이 대화에 이어서 묻기" })).toBeInTheDocument();
    expect(screen.queryByRole("searchbox", { name: "무엇이든 묻기" })).toBeNull();
    expect(screen.queryByRole("button", { name: "묶음 숨기기" })).toBeNull();
  });

  it("긴 코드 미리보기는 처음 12줄만 보이고 [전체 N줄 보기]로 펼친다", async () => {
    const quote = Array.from({ length: 20 }, (_, i) => `  line${i + 1}()`).join("\n");
    const first = PACK.items![0]!;
    const long = { ...PACK, items: [{ ...first, evidence: { ...first.evidence, quote } }] };
    mockApi(routes("S", { "GET /v1/workspaces/ws1/ask/threads/t1": thread({ pack: long }) }));
    renderApp("/answers/t1");
    const fold = await openFold("근거 코드");
    fireEvent.click(within(fold).getByRole("button", { name: /E1/ }));
    const more = within(fold).getByRole("button", { name: "전체 20줄 보기" });
    expect(more.previousElementSibling).toHaveClass("max-h-[15.5rem]");
    fireEvent.click(more);
    expect(more).toHaveAttribute("aria-expanded", "true");
    expect(more).toHaveTextContent("줄여 보기");
    expect(more.previousElementSibling).not.toHaveClass("max-h-[15.5rem]");
  });
});
