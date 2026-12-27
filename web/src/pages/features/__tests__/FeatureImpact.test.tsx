import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, onTestFinished, vi } from "vitest";
import { renderApp, testClient } from "@/src/test/api";
import { stubApi, Where } from "@/src/pages/knowledge/__tests__/fixtures";
import type { ImpactNode, ImpactRun } from "@/src/pages/code/impact/api";
import { setLang } from "@/src/shared/i18n";
import { featureApi, ORDERS } from "./fixtures";

const seed: ImpactNode = { id: "s101", fileId: 11, symbolId: 101, source: "shop-backend", path: "src/pay/service.ts", symbol: "src/pay/service.ts#calcDiscount", depth: 0, score: 1, component: "결제" };
const route: ImpactNode = { id: "s102", fileId: 12, source: "shop-backend", path: "src/pay/routes.ts", symbol: "src/pay/routes.ts#payRoute", depth: 1, score: 0.8, via: { from: "s101", kind: "call_resolved", certainty: "static" } };
const fetchPay: ImpactNode = { id: "s201", fileId: 21, source: "shop-frontend", path: "src/api/pay.ts", symbol: "src/api/pay.ts#fetchPay", depth: 2, score: 0.38,
  via: { from: "s102", kind: "http", certainty: "string_match", detail: "POST /v1/payments/${id} → /v1/payments/:id", cross: true } };

const RUN: ImpactRun = {
  id: "r1", label: "src/pay/service.ts#calcDiscount", state: "done", createdAt: "2026-11-26T00:00:00Z",
  input: { kind: "symbols", targets: ["src/pay/service.ts#calcDiscount"], prediction: "PayPage, 결제" },
  graph: {
    seeds: [seed], nodes: [route, fetchPay], uses: [],
    more: [{ id: "s104", fileId: 14, source: "shop-backend", path: "src/report/read.ts", symbol: "src/report/read.ts#readPayments", depth: 1, score: 0.24,
      via: { from: "s101", kind: "db_shared", certainty: "string_match", detail: "select payments" } }],
    related: [{ id: "f19", fileId: 19, source: "shop-backend", path: "src/pay/validate.ts", depth: 1, score: 0.16, via: { from: "s101", kind: "sibling", certainty: "related", detail: "src/pay/routes.ts" } }], notes: [], truncated: false,
    coupled: [{ source: "shop-backend", path: "src/pay/constants.ts", with: "src/pay/service.ts", support: 6, confidence: 0.8, staticAlso: false, window: "365d" }],
    ranked: [
      { source: "shop-backend", sourceId: "BE", path: "src/pay/routes.ts", score: 1.2, reasons: ["node", "coupled"] },
      { source: "shop-frontend", sourceId: "FE", path: "src/api/pay.ts", score: 0.4, reasons: ["node"] },
    ],
    policies: [{ cardId: "c1", title: "할인 요율", status: "unreviewed", grade: "code", node: "s101" }],
    tests: { files: [], untested: ["s101"] },
    askPeople: [{ identityId: "i1", displayName: "김선임", share: 0.43, files: 2, window: "365d" }],
    unseen: { counts: { dynamic_import: 1 }, items: [{ kind: "dynamic_import", source: "shop-backend", path: "src/loader.ts", line: 4, node: "f17" }], always: ["DB 트리거·저장 프로시저"] },
    stats: { seeds: 1, nodes: 2, folded: 1, files: 3, sources: 2, byDepth: { 1: 1, 2: 1 }, byCertainty: { static: 1, string_match: 1 }, components: ["shop-backend · 결제"], crossSources: 1 },
    prediction: { hits: [], extra: ["PayPage", "결제"], missed: ["shop-backend/src/pay/routes.ts"] },
  },
  summary: { status: "ok", items: [{ text: "`payRoute` 가 영향을 받는다.", nodes: ["s102"], grade: "code" }], removed: [{ text: "x", reason: "없는 근거 id" }] },
};

beforeEach(() => {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: query.includes("min-width: 1024px"), media: query, onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  }));
});
afterEach(() => { vi.unstubAllGlobals(); setLang("ko"); });

const B = "/v1/workspaces/ws1";
const PAGE = "/features/orders";

function api(extra: Record<string, unknown> = {}, mode: object = { mode: "standalone" }) {
  return featureApi({
    [`GET ${B}/impact/runs/r1`]: RUN,
    ...extra,
  }, mode);
}

const where = () => screen.getByTestId("where").textContent;
/** 기능 페이지의 "이걸 바꾸면 영향" 구역 — 결과는 그 안에 '영향' 제목 아래 보인다. */
const changeSection = async () => within(await screen.findByRole("region", { name: "이걸 바꾸면 영향" }));

describe("기능 페이지 ?run= — 영향 분석 결과", () => {
  it("다시 읽다 실패해도 읽어 둔 페이지와 결과를 그대로 둔다 — 오류 화면으로 바뀌며 문서가 줄고 스크롤이 0 으로 깎이지 않게", async () => {
    let fail = false;
    const flaky = (body: object) => () => (fail ? { status: 503, body: { error: "unavailable" } } : { body });
    const base = api();
    stubApi({
      ...base,
      "GET /v1/workspaces": flaky(base["GET /v1/workspaces"]!),
      [`GET ${B}/features/orders`]: flaky(ORDERS),
      [`GET ${B}/impact/runs/r1`]: flaky(RUN),
    });
    const client = testClient();
    renderApp(`${PAGE}?run=r1`, undefined, client);
    const section = await changeSection();
    await section.findByRole("list", { name: "깊이 2 목록" });
    fail = true;
    await client.refetchQueries();
    // 세 쿼리 모두 다시 읽기에 실패했다
    await waitFor(() => expect(client.getQueryCache().findAll().filter((q) => q.state.errorUpdateCount > 0).length).toBeGreaterThanOrEqual(3));
    expect(screen.getByRole("region", { name: "이걸 바꾸면 영향" })).toBeInTheDocument();
    expect(section.getByRole("list", { name: "깊이 2 목록" })).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "주의할 규칙" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /다시 시도/ })).toBeNull();
  });

  it("shows the result under the 영향 heading inside the change section, not as a screen of its own", async () => {
    stubApi(api());
    renderApp(`${PAGE}?run=r1`, <Where />);
    const section = await changeSection();
    const depth2 = await section.findByRole("list", { name: "깊이 2 목록" });
    expect(section.getByRole("heading", { level: 3, name: "영향" })).toBeInTheDocument();
    // 결과 자리는 기능 페이지 하나 — 옛 분석 화면의 제목·"변경" 칩·대상 탭 줄이 없다
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
    expect(screen.queryByRole("navigation", { name: "대상 보기" })).toBeNull();
    expect(within(depth2).getByText("fetchPay")).toBeInTheDocument();
    expect(within(depth2).getByText(/HTTP 호출 · 저장소 넘음/)).toBeInTheDocument();
    expect(where()).toBe(`${PAGE}?run=r1`);
  });

  it("lists first files, rules, people, tests and unseen in the result", async () => {
    // 규칙 c1 은 이 기능(주문), 먼저 볼 파일 routes.ts 는 다른 기능(결제)의 것
    const pay = { ...ORDERS, id: "pay", name: "결제", files: ["shop-backend:src/pay/routes.ts"], routes: [], main: "" };
    stubApi(api({ "GET /v1/workspaces/ws1/features": { features: [{ ...ORDERS, cards: ["c1"] }, pay] } }));
    renderApp(`${PAGE}?run=r1`);
    const section = await changeSection();
    await section.findByRole("list", { name: "깊이 2 목록" });
    expect(section.getByText("`payRoute` 가 영향을 받는다.")).toBeInTheDocument();
    const rules = section.getByRole("region", { name: "걸리는 규칙" });
    // 규칙은 그 카드가 든 기능 페이지의 주의할 규칙 — 지금 페이지면 ?run= 을 지켜 결과가 닫히지 않는다
    expect(await within(rules).findByRole("link", { name: "할인 요율" })).toHaveAttribute("href", "/features/orders?run=r1#watch");
    expect(within(section.getByRole("list", { name: "물어볼 사람 목록" })).getByText("김선임")).toBeInTheDocument();
    expect(within(section.getByRole("list", { name: "테스트가 닿지 않는 변경" })).getByText(/calcDiscount/)).toBeInTheDocument();
    expect(section.getByText((_, el) => el?.tagName === "LI" && (el.textContent ?? "").startsWith("⚠ 동적 import 1곳"))).toBeInTheDocument();
    const ranked = within(section.getByRole("list", { name: "먼저 볼 파일" })).getAllByRole("listitem");
    expect(ranked[0]).toHaveTextContent("1shop-backend · src/pay/routes.ts");
    // 파일은 그 파일이 든 기능 페이지의 코드 위치, 든 기능이 없는 파일은 링크 없이 글
    expect(within(ranked[0]!).getByRole("link")).toHaveAttribute("href", "/features/pay#code");
    expect(ranked.slice(1).every((li) => within(li).queryByRole("link") === null)).toBe(true);
    expect(section.getByText(/맞힘/).textContent).toBe("맞힘 0 · 빠뜨림 1 · 과다 2");
  });

  it("keeps the run date in one piece and says what a cut-off result means without a depth control it lacks (QA-30)", async () => {
    stubApi(api({ [`GET ${B}/impact/runs/r1`]: { ...RUN, graph: { ...RUN.graph, truncated: true } } }));
    renderApp(`${PAGE}?run=r1`);
    const section = await changeSection();
    await section.findByRole("list", { name: "깊이 2 목록" });
    const date = section.getByText((_, el) => el?.tagName === "SPAN" && el.classList.contains("whitespace-nowrap") && /2026|26\./.test(el.textContent ?? ""));
    // 머리는 사람이 읽는 이름(대상이 이 기능의 API 가 아니면 기능 이름) — 코드 이름(저장소:경로#심볼)이 아니다
    expect(date.parentElement?.textContent).toMatch(/^주문 · /);
    expect(section.getAllByText(/이어진 파일이 너무 많아 일부만 담았어요/).length).toBeGreaterThan(0);
    expect(document.body.textContent).not.toMatch(/깊이를 줄여/);
  });

  it("shows nothing but the change list when there is no ?run=", async () => {
    stubApi(api());
    renderApp(PAGE);
    const section = await changeSection();
    expect(section.getByRole("button", { name: "이걸 바꾸면?" })).toBeInTheDocument();
    expect(section.queryByRole("heading", { level: 3, name: "영향" })).toBeNull();
  });
});

/** 접힌 <details> 안(요약 줄 빼고)은 빼고 보이는 글만. */
function visibleText(el: Element): string {
  if (el instanceof HTMLDetailsElement && !el.open) { return el.querySelector("summary")?.textContent ?? ""; }
  return [...el.childNodes].map((n) => (n instanceof Element ? visibleText(n) : (n.textContent ?? ""))).join(" ");
}

describe("기능 페이지 결과는 코드 이름 대신 업무 이름 (회귀)", () => {
  it("the head, the direct rows and the folded rest show business names; function, repository and path only when unfolded", async () => {
    const pay = { ...ORDERS, id: "pay", name: "결제", files: ["shop-backend:src/pay/routes.ts"], routes: [], main: "" };
    stubApi(api({
      "GET /v1/workspaces/ws1/features": { features: [ORDERS, pay] },
      [`POST ${B}/impact`]: { ...RUN, id: "r2", state: "queued", graph: undefined },
      [`GET ${B}/impact/runs/r2`]: { ...RUN, id: "r2", label: "be:src/routes/orders.ts#create" },
    }));
    renderApp(PAGE);
    const section = await changeSection();
    const button = section.getByRole("button", { name: "이걸 바꾸면?" });
    fireEvent.click(button);
    const row = button.closest("li")!;
    const direct = await within(row).findByRole("list", { name: "바로 쓰는 곳 1" });
    // 줄 제목은 그 파일이 든 기능 이름, 머리는 누른 API
    expect(within(direct).getByText("결제")).toBeInTheDocument();
    expect(within(row).getByText(/^API POST \/orders/)).toBeInTheDocument();
    const shown = visibleText(row);
    for (const code of ["payRoute", "routes.ts", "shop-backend", "#create", "src/pay", "calcDiscount"]) {
      expect(shown).not.toContain(code);
    }
    // 펼치면 함수·저장소·파일:줄
    const line = within(direct).getByText("결제").closest("details")!;
    fireEvent.click(within(line).getByText("결제"));
    expect(line.open).toBe(true);
    expect(within(line).getByText("payRoute")).toBeInTheDocument();
    expect(within(line).getByText("shop-backend · src/pay/routes.ts")).toBeInTheDocument();
  });
});

describe("바로 쓰는 곳은 같은 업무 이름을 한 줄로 묶는다", () => {
  it("one row per business name with its function count, at most 5 rows, the head counting rows (places in parentheses)", async () => {
    const pay = { ...ORDERS, id: "pay", name: "결제", files: ["shop-backend:src/pay/routes.ts", "shop-backend:src/pay/refund.ts"], routes: [], main: "" };
    const near = (i: number, path: string, symbol: string): ImpactNode => ({ id: `d${i}`, fileId: 100 + i, source: "shop-backend", path, symbol: `${path}#${symbol}`, line: i, depth: 1, score: 0.5,
      via: { from: "s101", kind: "call_resolved", certainty: "static" } });
    const nodes = [near(1, "src/pay/routes.ts", "payRoute"), near(2, "src/pay/refund.ts", "refundRoute"), near(3, "src/pay/routes.ts", "voidRoute"),
      ...[4, 5, 6, 7, 8].map((i) => near(i, `src/misc/m${i}.ts`, `m${i}`))];
    const run = { ...RUN, id: "r3", graph: { ...RUN.graph!, nodes } };
    stubApi(api({
      "GET /v1/workspaces/ws1/features": { features: [ORDERS, pay] },
      [`POST ${B}/impact`]: { ...RUN, id: "r3", state: "queued", graph: undefined },
      [`GET ${B}/impact/runs/r3`]: run,
    }));
    renderApp(PAGE);
    const section = await changeSection();
    fireEvent.click(section.getByRole("button", { name: "이걸 바꾸면?" }));
    // 결제 3곳이 한 줄, 이름 없는 파일 5개는 파일마다 — 줄 6개 중 5줄만
    const list = await section.findByRole("list", { name: "바로 쓰는 곳 6 (8곳)" });
    const rows = within(list).getAllByRole("listitem").filter((li) => li.parentElement === list);
    expect(rows).toHaveLength(5);
    const payRow = rows[0]!;
    expect(within(payRow).getByText("결제")).toBeInTheDocument();
    expect(within(payRow).getByText("· 함수 3개")).toBeInTheDocument();
    expect(within(list).getAllByText("결제")).toHaveLength(1);
    // 펼치면 함수마다 저장소·파일:줄
    const details = payRow.querySelector("details")!;
    expect(details.open).toBe(false);
    fireEvent.click(within(payRow).getByText("결제"));
    expect(details.open).toBe(true);
    expect(within(payRow).getByText("payRoute")).toBeInTheDocument();
    expect(within(payRow).getByText("shop-backend · src/pay/refund.ts:2")).toBeInTheDocument();
    expect(within(payRow).getByText("shop-backend · src/pay/routes.ts:3")).toBeInTheDocument();
  });
});

describe("기능 페이지에서 [이걸 바꾸면?] 시작", () => {
  it("starts an analysis for the picked API and opens the result right under that row, keeping the address and the scroll", async () => {
    const calls = stubApi(api({
      [`POST ${B}/impact`]: { ...RUN, id: "r2", state: "queued", graph: undefined },
      [`GET ${B}/impact/runs/r2`]: { ...RUN, id: "r2" },
    }));
    const scroll = vi.fn();
    const was = Element.prototype.scrollIntoView;
    Element.prototype.scrollIntoView = scroll;
    onTestFinished(() => { Element.prototype.scrollIntoView = was; });
    renderApp(PAGE, <Where />);
    const section = await changeSection();
    const button = section.getByRole("button", { name: "이걸 바꾸면?" });
    // 처음 그릴 때 키트 위쪽 섹션 탭(nav="top")이 현재 탭을 보이는 자리로 옮긴다 — 여기서 재는 것은 누른 뒤의 스크롤뿐
    scroll.mockClear();
    fireEvent.click(button);
    const row = button.closest("li")!;
    // 직접 영향 몇 줄은 바로, 나머지(깊이 2+·근거)는 '전체 결과'에 접혀 있다
    const direct = await within(row).findByRole("list", { name: "바로 쓰는 곳 1" });
    expect(within(direct).getByText("payRoute")).toBeInTheDocument();
    expect(within(row).getByText("전체 결과 2곳").closest("details")).not.toHaveAttribute("open");
    expect(within(row).getByRole("heading", { level: 3, name: "영향" })).toBeInTheDocument();
    expect(calls.find((c) => c.method === "POST" && c.url.pathname === `${B}/impact`)?.body).toEqual({ kind: "symbols", targets: ["be:src/routes/orders.ts#create"] });
    // 주소(?run=)를 바꾸지 않는다 — 앱을 품은 셸은 주소가 바뀌면 맨 위로 스크롤한다. 누른 자리에서 펼치니 내려가지도 않는다
    expect(where()).toBe(PAGE);
    expect(scroll).not.toHaveBeenCalled();
  });

  it("shows the reason when starting fails and no result is drawn", async () => {
    stubApi(api({ [`POST ${B}/impact`]: () => ({ status: 500, body: { error: "boom" } }) }));
    renderApp(PAGE, <Where />);
    const section = await changeSection();
    fireEvent.click(section.getByRole("button", { name: "이걸 바꾸면?" }));
    expect(await screen.findByRole("alert")).toBeInTheDocument();
    expect(where()).toBe(PAGE);
  });
});

describe("lists the server sent as null (oss-r1 M2)", () => {
  it("draws the result when coupled and other lists are null", async () => {
    const nulls = { ...RUN, id: "r6", graph: { ...RUN.graph!, coupled: null, more: null, uses: null, related: null, ranked: null, policies: null,
      askPeople: null, notes: null, hiddenCoupled: null, tests: { files: null, untested: null }, unseen: { counts: null, items: null, always: null },
      stats: { ...RUN.graph!.stats, components: null } }, summary: { ...RUN.summary!, removed: null } } as unknown as ImpactRun;
    stubApi(api({ [`GET ${B}/impact/runs/r6`]: nulls }));
    renderApp(`${PAGE}?run=r6`);
    expect(await screen.findByRole("list", { name: "깊이 2 목록" })).toBeInTheDocument();
    expect(screen.queryByText("이 화면을 그리지 못했어요")).toBeNull();
  });

  it("a screen that still throws keeps the shell: the error state, not a blank app", async () => {
    const spy = vi.spyOn(console, "error").mockImplementation(() => {});
    const broken = { ...RUN, id: "r7", graph: { ...RUN.graph!, nodes: [null] } } as unknown as ImpactRun;
    stubApi(api({ [`GET ${B}/impact/runs/r7`]: broken }));
    renderApp(`${PAGE}?run=r7`);
    expect(await screen.findByText("이 화면을 그리지 못했어요")).toBeInTheDocument();
    expect(screen.getAllByRole("link", { name: /기능/ }).length).toBeGreaterThan(0); // 메뉴는 살아 있다
    spy.mockRestore();
  });
});

describe("failed run", () => {
  const RAW = "impact: no extracted snapshot — sync and extract first";
  const FAILED: ImpactRun = { ...RUN, id: "r5", state: "failed", graph: undefined, summary: undefined, error: RAW,
    errorCode: "NO_EXTRACT", errorMessage: "아직 코드를 읽은 결과가 없어 분석하지 못했어요." };

  it("standalone: the plain line, the way forward and 지금 모으기 — never the raw error", async () => {
    const calls = stubApi(api({ [`GET ${B}/impact/runs/r5`]: FAILED, [`POST ${B}/collect/now`]: { run: { state: "collect" } } }));
    renderApp(`${PAGE}?run=r5`);
    expect(await screen.findByText("분석하지 못했어요")).toBeInTheDocument();
    expect(screen.getByText(/아직 코드를 읽은 결과가 없어 분석하지 못했어요\./)).toBeInTheDocument();
    expect(screen.getByText(/지금 모은 뒤 다시 분석해요\./)).toBeInTheDocument();
    expect(screen.queryByText(new RegExp(RAW))).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: "지금 모으기" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url.pathname === `${B}/collect/now`)).toBe(true));
  });

  it("Witems: collect on the Mac, no collect button", async () => {
    stubApi(api({ [`GET ${B}/impact/runs/r5`]: FAILED }, { mode: "witems", readOnly: true }));
    renderApp(`${PAGE}?run=r5`);
    expect(await screen.findByText(/맥에서 다음 수집 뒤 다시 분석해요\./)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "지금 모으기" })).toBeNull();
    expect(screen.queryByText(new RegExp(RAW))).toBeNull();
  });

  it("other failures show only the server line", async () => {
    stubApi(api({ [`GET ${B}/impact/runs/r5`]: { ...FAILED, error: "get impact run: database is locked", errorCode: "ANALYZE_FAILED", errorMessage: "분석 중 문제가 생겨 끝내지 못했어요." } }));
    renderApp(`${PAGE}?run=r5`);
    expect(await screen.findByText("분석 중 문제가 생겨 끝내지 못했어요.")).toBeInTheDocument();
    expect(screen.queryByText(/database is locked/)).toBeNull();
    expect(screen.queryByRole("button", { name: "지금 모으기" })).toBeNull();
  });
});

describe("English", () => {
  it("shows the impact result in English when the language is en", async () => {
    setLang("en");
    stubApi(api());
    renderApp(`${PAGE}?run=r1`);
    const depth2 = await screen.findByRole("list", { name: "Depth 2 list" });
    expect(screen.getByRole("heading", { level: 3, name: "Impact" })).toBeInTheDocument();
    expect(within(depth2).getByText(/HTTP call · Crosses repositories/)).toBeInTheDocument();
    expect(screen.getByRole("region", { name: "Rules that apply" })).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "People to ask" })).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Files to check first" })).toBeInTheDocument();
    expect(screen.getByRole("list", { name: "Changes no test reaches" })).toBeInTheDocument();
  });
});

describe("사람 정보는 기능 페이지와 영향 결과가 같은 기준 기간·같은 정의 (감사 N3)", () => {
  it("both say the period the same way, and an owner on record is not 'no one' on the other side", async () => {
    // 바꾸는 파일에 이력이 없다 → 기능 페이지도 영향 결과도 같은 사람을 '기록상 담당'으로
    const feature = { ...ORDERS, changes: 0, people: [{ name: "dev-a", commits: 0 }] };
    const graph = {
      ...RUN.graph!,
      // 이력이 90일 안에 없으면 서버는 더 긴 기간으로 넘어가며 그 기간을 그대로 적는다 — 여기서는 90일 안에 있는 경우
      askPeople: [{ identityId: "i2", displayName: "dev-b", share: 1, files: 1, window: "90d" }],
      changePeople: [{ identityId: "i1", displayName: "dev-a", share: 1, files: 0, window: "365d", onRecord: true }],
      areaPeople: [{ area: "src/api", source: "shop-frontend", files: 1,
        people: [{ identityId: "i2", displayName: "dev-b", share: 1, files: 1, window: "90d", commits: 1, lastAt: "2026-10-27T00:00:00Z" }] }],
    };
    stubApi(api({
      "GET /v1/workspaces/ws1/features": { features: [feature] },
      "GET /v1/workspaces/ws1/features/orders": feature,
      [`GET ${B}/impact/runs/r1`]: { ...RUN, graph },
    }));
    renderApp(`${PAGE}?run=r1`);
    const section = await changeSection();
    await section.findByRole("list", { name: "깊이 2 목록" });
    const text = section.getByRole("heading", { level: 3, name: "챙길 사람" }).parentElement!.parentElement!.textContent ?? "";
    expect(text).toContain("dev-a기록상 담당");
    expect(text).toContain("최근 90일 0커밋");
    const change = section.getByRole("region", { name: "바꾸는 코드" });
    expect(change).toHaveTextContent("dev-a기록상 담당");
    expect(change).not.toHaveTextContent("기록상 담당 없음");
    expect(section.getByRole("region", { name: "영향받는 쪽" })).toHaveTextContent("최근 90일 1커밋");
    // 한 화면 안의 기준 기간은 하나
    const periods = new Set([...(screen.getByRole("region", { name: "이걸 바꾸면 영향" }).textContent ?? "").matchAll(/최근 (\d+)일/g)].map((m) => m[1]));
    expect([...periods]).toEqual(["90"]);
    // 두 곳은 보는 범위가 다르다 — 숫자는 그대로 두고 범위를 꼬리표로 밝힌다
    expect(section.getByRole("heading", { level: 3, name: "챙길 사람" }).parentElement).toHaveTextContent("챙길 사람이 기능 전체 기준");
    expect(change).toHaveTextContent("바꾸는 파일 기준");
    expect(section.getByRole("region", { name: "영향받는 쪽" })).toHaveTextContent("닿는 파일 기준");
    expect(document.body.textContent).not.toMatch(/30일|이력에 없음/);
  });
});

describe("영향 숫자와 '너무 많아' 문구 (감사 N6)", () => {
  it("labels the file count as the total with the change, and says nothing about a cut when nothing was cut", async () => {
    stubApi(api());
    renderApp(`${PAGE}?run=r1`);
    const section = await changeSection();
    await section.findByRole("list", { name: "깊이 2 목록" });
    // 직접 1 + 영향 2 = 전체 파일 3(바꾸는 코드 포함) — 괄호로 영향의 일부처럼 보이지 않게
    const stat = section.getAllByText((_, el) => el?.tagName === "P" && (el.textContent ?? "").startsWith("직접 변경 "))[0]!;
    expect(stat.textContent).toBe("직접 변경 1 · 영향 2 · 전체 파일 3 · 저장소 2 · 저장소를 넘는 연결 1 · 접어 둔 1곳");
    expect(document.body.textContent).not.toMatch(/너무 많아/);
  });
});

describe("바로 쓰는 곳 줄의 이름과 연결 종류는 따로 보인다 (감사 S10)", () => {
  it("the kind of link and 'crosses repositories' are tags apart from the name", async () => {
    const pay = { ...ORDERS, id: "pay", name: "결제", routes: [{ key: "be:POST /v1/payments/:id", label: "POST /v1/payments/:id", target: "be:src/pay.ts#pay", callers: 1 }], main: "be:POST /v1/payments/:id" };
    const run = { ...RUN, graph: { ...RUN.graph!, nodes: [{ ...fetchPay, depth: 1 }] } };
    stubApi(api({ "GET /v1/workspaces/ws1/features": { features: [ORDERS, pay] }, [`GET ${B}/impact/runs/r1`]: run }));
    renderApp(`${PAGE}?run=r1`);
    const section = await changeSection();
    const direct = await section.findByRole("list", { name: "바로 쓰는 곳 1" });
    const name = within(direct).getByText("결제");
    const cross = within(direct).getByText("저장소 넘음");
    expect(name.textContent).toBe("결제");
    expect(cross.textContent).toBe("저장소 넘음");
    expect(cross).not.toBe(name);
    expect(cross.className).toContain("border");
  });
});
