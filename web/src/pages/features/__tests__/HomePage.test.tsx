import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import { setWitemsRuntime } from "@/src/shared/config/runtime";
import { setLang } from "@/src/shared/i18n";
import { mockApi, renderApp } from "@/src/test/api";
import { appPath, type TodayCard } from "@/src/pages/today/api";

const WS = { id: "ws1", name: "Orbit 주문", dbFile: "ws1.db", createdAt: "2026-11-25T00:00:00Z" };
const AS_OF = "2026-11-26T23:10:00+09:00";
const S_MODE = { mode: "standalone" };
const W_MODE = { mode: "witems", readOnly: true };

function setup(step: number, extra: Partial<NonNullable<TodayCard["onboarding"]>> = {}): TodayCard[] {
  return [{
    id: "setup", kind: "todo", title: "첫 사용", rows: [], more: { label: "이어 하기", href: "/" }, asOf: AS_OF,
    onboarding: { text: "atlas 첫 사용", actionLabel: "이어 하기", href: "/", step, of: 3, ...extra },
  }];
}

const feature = { id: "orders", name: "주문", named: true, nameBy: "ai", line: "주문을 받아 저장한다", words: ["order"], main: "be:POST /orders",
  routes: [{ key: "be:POST /orders", label: "POST /orders", target: "be:src/routes/orders.ts", callers: 1 }],
  journeys: null, sources: ["be"], files: ["be:src/routes/orders.ts"], tables: null, cards: null, owners: null, changes: 3, window: "90d", people: null, mainTables: null };

const routes = (mode: object, cards: TodayCard[] | (() => { status: number; body: unknown }), ws: object[] = [WS]) => ({
  "GET /v1/mode": mode,
  "GET /v1/workspaces": { workspaces: ws },
  [`GET /v1/today-cards?detail=1${ws.length ? "&ws=ws1" : ""}`]: cards,
  "GET /v1/workspaces/ws1/features": { features: [feature] },
});

function stubClipboard() {
  const writeText = vi.fn(async () => {});
  Object.defineProperty(navigator, "clipboard", { value: { writeText }, configurable: true });
  return writeText;
}

afterEach(() => { setWitemsRuntime(null); setLang("ko"); });

describe("처음 화면 `/` — 기능 목록 또는 첫 사용 카드", () => {
  it("이름 근거대로 배지를 단다: 경로 낱말을 풀어 쓴 이름은 'API 경로', 코드 낱말일 때만 '코드 낱말'", async () => {
    const byPath = { ...feature, id: "dict-item", name: "Dict item", named: false, nameBy: "path", line: undefined, aliases: ["Register", "Sign up"] };
    const code = { ...feature, id: "x1", name: "x1", named: false, nameBy: "", line: undefined };
    mockApi({ ...routes(S_MODE, []), "GET /v1/workspaces/ws1/features": { features: [feature, byPath, code] } });
    renderApp("/");
    const pathCard = await screen.findByRole("link", { name: /Dict item/ });
    expect(within(pathCard).getByText("API 경로")).toBeInTheDocument();
    expect(within(pathCard).queryByText("코드 낱말")).toBeNull();
    expect(within(screen.getByRole("link", { name: /x1/ })).getByText("코드 낱말")).toBeInTheDocument();
    expect(screen.getAllByText("코드 낱말")).toHaveLength(1);
  });

  it("이름 배지에는 설명이 붙는다 — 툴팁(title)과 스크린리더 글(sr-only): 어디서 온 이름이고 아직 업무 이름이 없다는 말 (oss-r7 S15)", async () => {
    const byPath = { ...feature, id: "dict-item", name: "Dict item", named: false, nameBy: "path", line: undefined };
    mockApi({ ...routes(S_MODE, []), "GET /v1/workspaces/ws1/features": { features: [feature, byPath] } });
    renderApp("/");
    const badge = (await within(await screen.findByRole("link", { name: /Dict item/ })).findByText("API 경로")).closest("span[title]") as HTMLElement;
    expect(badge.getAttribute("title")).toBe("API 경로의 첫 마디로 붙인 이름이에요. 아직 업무 이름이 없어요");
    expect(within(badge).getByText(/아직 업무 이름이 없어요/)).toHaveClass("sr-only");
  });

  it("목록을 못 읽으면(서버가 꺼짐) 이유와 해결 방법을 함께 보인다 — '불러오지 못했어요' 한 줄만 두지 않는다 (oss-r7 S18)", async () => {
    mockApi({ ...routes(S_MODE, []), "GET /v1/workspaces/ws1/features": () => { throw new TypeError("Failed to fetch"); } });
    renderApp("/");
    const alert = await screen.findByRole("alert");
    expect(alert).toHaveTextContent("atlas 에 연결하지 못했어요. 실행 중인지 확인한 뒤 다시 시도해 주세요.");
    expect(within(alert).getByRole("button", { name: "다시 시도" })).toBeInTheDocument();
  });

  it("작업 공간이 없고 첫 사용 카드도 없으면 빈 기능 목록 대신 공용 빈 상태로 수집 설정을 연다", async () => {
    mockApi(routes(S_MODE, [], []));
    renderApp("/");
    expect(await screen.findByText("아직 모은 자료가 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "첫 사용 이어 하기" })).toHaveAttribute("href", "/settings/collect");
    expect(screen.queryByText("맞는 기능이 없어요.")).toBeNull();
  });

  it("모드를 못 읽어도(구버전 서버 404) 기능 목록을 한 번 열고 모드·작업 공간을 되풀이해 읽지 않는다", async () => {
    const r: Record<string, unknown> = routes(S_MODE, []);
    delete r["GET /v1/mode"];
    const calls = mockApi(r as Parameters<typeof mockApi>[0]);
    renderApp("/");
    // 모드 404 는 react-query 재시도 뒤에 자리를 잡는다 — 그동안 목록이 한 번 다시 그려질 수 있어 요소가 아니라 화면을 본다
    await waitFor(() => expect(screen.getByRole("link", { name: /주문을 받아 저장한다/ })).toBeInTheDocument(), { timeout: 4000 });
    await new Promise((done) => setTimeout(done, 500));
    expect(screen.getByRole("link", { name: /주문을 받아 저장한다/ })).toBeInTheDocument();
    expect(calls.filter((c) => c.url === "/v1/mode").length).toBeLessThanOrEqual(3);
    expect(calls.filter((c) => c.url === "/v1/workspaces").length).toBeLessThanOrEqual(3);
  });

  it("첫 사용 카드가 없으면(수집 구성이 끝남) 기능 목록을 보이고 첫 사용 카드는 없다", async () => {
    mockApi(routes(S_MODE, []));
    renderApp("/");
    expect(await screen.findByRole("link", { name: /주문/ })).toHaveAttribute("href", "/features/orders");
    expect(screen.queryByRole("region", { name: "첫 사용" })).toBeNull();
    // 시안 검수용 대조 상자는 제품 화면에 없다
    expect(screen.queryByText(/시안|단점/)).toBeNull();
  });

  it("첫 사용 카드가 있으면 기능 목록 대신 그 카드만 보인다 — 화면 틀은 기능 목록과 같은 split, 카드 본문만 읽기 폭", async () => {
    mockApi(routes(S_MODE, setup(2)));
    renderApp("/");
    expect(await screen.findByRole("region", { name: "첫 사용" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /주문/ })).toBeNull();
    expect(document.querySelector(".fg-page")).toHaveClass("fg-page--split");
  });

  it("첫 사용 카드를 못 읽으면 기능 목록으로 열린다(첫 사용 판정은 그 한 응답뿐)", async () => {
    mockApi(routes(S_MODE, () => ({ status: 500, body: { error: "boom" } })));
    renderApp("/");
    expect(await screen.findByRole("link", { name: /주문/ })).toBeInTheDocument();
  });
});

describe("첫 사용 — 단독판(S)", () => {
  it("① 작업 공간 만들기 대화상자에서 이름 하나로 만든다", async () => {
    const calls = mockApi({ ...routes(S_MODE, setup(1), []), "POST /v1/workspaces": { ...WS, id: "ws9" } });
    renderApp("/");
    const card = await screen.findByRole("region", { name: "첫 사용" });
    expect(within(card).getByText("1/3 · 작업 공간 만들기")).toBeInTheDocument();
    expect(within(card).getByText("작업 공간이 아직 없어요")).toBeInTheDocument();
    const steps = within(card).getByRole("list", { name: "첫 사용 단계" });
    expect(within(steps).getAllByRole("listitem").map((li) => li.textContent)).toEqual(["작업 공간 만들기지금", "저장소 고르기다음", "첫 수집다음"]);
    fireEvent.click(within(card).getByRole("button", { name: "작업 공간 만들기" }));
    const dialog = await screen.findByRole("dialog", { name: "작업 공간 만들기" });
    // 힌트가 본문 마지막 줄이라도 푸터 선에 붙지 않게 본문이 아래 여백을 가진다(키트 본문 아래 여백 0, oss-r6 S1)
    expect(within(dialog).getByText("제품이나 팀 이름").closest(".pb-6")).not.toBeNull();
    fireEvent.change(within(dialog).getByLabelText("이름"), { target: { value: "Orbit 주문" } });
    fireEvent.click(within(dialog).getByRole("button", { name: "작업 공간 만들기" }));
    await waitFor(() => expect(calls.find((c) => c.method === "POST")?.body).toEqual({ name: "Orbit 주문" }));
  });

  it("② 저장소 폴더 추가는 서버가 준 단계 주소로 간다", async () => {
    mockApi(routes(S_MODE, setup(2, { stepHref: "/settings/collect/ws1", stepText: "모을 저장소 폴더를 골라 주세요" })));
    renderApp("/");
    expect(await screen.findByText("2/3 · 저장소 고르기")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "저장소 폴더 추가" })).toHaveAttribute("href", "/settings/collect/ws1");
  });

  it("③ 지금 모으기를 누르면 수집을 시작하고, 도는 동안 진행 단계를 보인다(맥 연결이면 올림까지)", async () => {
    let run: { state: string; upload: boolean; startedAt: string } | null = null;
    const calls = mockApi({
      ...routes(S_MODE, setup(3)),
      "GET /v1/workspaces/ws1/collect/now": () => ({ body: { run } }),
      "POST /v1/workspaces/ws1/collect/now": () => { run = { state: "collect", upload: true, startedAt: AS_OF }; return { status: 202, body: { run } }; },
      "GET /v1/workspaces/ws1/jobs": () => ({ body: { jobs: run ? [{ id: "j1", kind: "graph", state: "running", attempts: 1, createdAt: AS_OF, input: null }] : [] } }),
    });
    renderApp("/");
    fireEvent.click(await screen.findByRole("button", { name: "지금 모으기" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url === "/v1/workspaces/ws1/collect/now")).toBe(true));
    const progress = await screen.findByRole("status", { name: "진행 단계" });
    await waitFor(() => expect(progress.querySelector("[aria-current=step]")?.textContent).toBe("그래프"));
    expect(progress).toHaveTextContent("파싱→그래프→이력→정책 후보→서술→올림");
  });
});

describe("첫 사용 — Witems(W)", () => {
  it("① 맥 연결 토큰을 만들면 토큰과 맥 명령 한 줄을 보이고, 닫으면 응답을 기다린다", async () => {
    const copy = stubClipboard();
    mockApi({
      ...routes({ ...W_MODE, publishTo: "https://w.example/apps-api/atlas" }, setup(1)),
      "GET /v1/collector-token": { collector: null },
      "POST /v1/collector-token": { token: "atc_abc", collector: { id: "k1", createdAt: AS_OF, lastUsedAt: null } },
    });
    renderApp("/");
    expect(await screen.findByText("1/3 · 맥 연결")).toBeInTheDocument();
    fireEvent.click(await screen.findByRole("button", { name: "맥 연결 토큰 만들기" }));
    const dialog = await screen.findByRole("dialog", { name: "맥 연결 토큰" });
    expect(within(dialog).getByDisplayValue("atc_abc")).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "명령 복사" }));
    await waitFor(() => expect(copy).toHaveBeenCalledWith(expect.stringContaining("'https://w.example/apps-api/atlas' 'atc_abc' | atlas collector --setup && atlas collector --install-agent")));
    fireEvent.click(within(dialog).getByRole("button", { name: "닫기" }));
    expect(await screen.findByText("맥의 응답을 기다리는 중")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "토큰 다시 보기" }));
    expect(await screen.findByRole("dialog", { name: "맥 연결 토큰" })).toBeInTheDocument();
  });

  it("② 저장소 고르기는 설정 › 수집 › 새 작업 공간으로 간다", async () => {
    mockApi(routes(W_MODE, setup(2)));
    renderApp("/");
    expect(await screen.findByText("2/3 · 저장소 고르기")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "저장소 고르기" })).toHaveAttribute("href", "/settings/collect?new=1");
  });

  it("③ 지금 모으기는 맥에 요청을 남기고, 맥이 알리는 단계를 보인다(예전 수집기면 한 줄)", async () => {
    const plan = { id: "p1", name: "shop", repos: [], sources: [], createdAt: AS_OF, updatedAt: AS_OF, applied: null, run: null };
    let request: { id: string; requestedAt: string; stage: string } | null = null;
    let recent = true;
    const calls = mockApi({
      ...routes(W_MODE, setup(3)),
      "GET /v1/collection": () => ({ body: { workspaces: [{ ...plan, request }], inventory: null, report: null, requestCheck: { at: AS_OF, recent } } }),
      "POST /v1/collection/workspaces/p1/collect-now": () => { request = { id: "r1", requestedAt: AS_OF, stage: "requested" }; return { status: 202, body: { request } }; },
    });
    renderApp("/");
    expect(await screen.findByText("맥이 다음에 깨어날 때 모아요(최대 1시간)")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "지금 수집" })).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: "지금 모으기" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url === "/v1/collection/workspaces/p1/collect-now")).toBe(true));
    const progress = await screen.findByRole("status", { name: "진행 단계" });
    expect(progress).toHaveTextContent("받음→수집→분석→올림");
    expect(progress.querySelector("[aria-current=step]")?.textContent).toBe("받음");
    expect(screen.queryByText("맥 수집기를 새 판으로 바꾸면 바로 모을 수 있어요")).toBeNull();
    // the Mac says it is analysing; an older Mac never checks: one line
    request = { id: "r1", requestedAt: AS_OF, stage: "analyze" };
    recent = false;
    expect(await screen.findByText("맥 수집기를 새 판으로 바꾸면 바로 모을 수 있어요", {}, { timeout: 8000 })).toBeInTheDocument();
    expect(screen.getByRole("status", { name: "진행 단계" }).querySelector("[aria-current=step]")?.textContent).toBe("분석");
  }, 15000);
});

describe("appPath", () => {
  it("셸 basePath 를 뗀다", () => {
    setWitemsRuntime({ basePath: "/apps/atlas", apiBase: "/apps-api/atlas/", portal: document.body, setTitle: () => {} });
    expect(appPath("/apps/atlas/features/orders?run=r1")).toBe("/features/orders?run=r1");
    expect(appPath("/apps/atlas/")).toBe("/");
    expect(appPath("/apps/atlas")).toBe("/");
    expect(appPath("/apps/atlas?x=1")).toBe("/?x=1");
    setWitemsRuntime(null);
    expect(appPath("/features/orders")).toBe("/features/orders");
  });
});


describe("첫 사용 — 영어 화면", () => {
  it("단독판 ①: 단계 문장·주 버튼·단계 목록이 영어", async () => {
    setLang("en");
    mockApi(routes(S_MODE, setup(1), []));
    renderApp("/");
    expect(await screen.findByText("There is no workspace yet")).toBeInTheDocument();
    expect(screen.getByRole("button", { name: "Create a workspace" })).toBeInTheDocument();
    const steps = screen.getByRole("list", { name: "First-use steps" });
    expect(steps).toHaveTextContent("Choose repositories");
    expect(steps).toHaveTextContent("Now");
  });
});
