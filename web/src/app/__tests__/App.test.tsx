import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useLocation } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import type { Feature } from "@/src/pages/features/api";
import { legacyPlace, legacyTarget } from "../LegacyRedirect";

const WS = { id: "ws1", name: "Acme Shop", dbFile: "ws1.db", createdAt: "2026-11-25T00:00:00Z" };
const WS2 = { id: "ws2", name: "orbit 마켓", dbFile: "ws2.db", createdAt: "2026-11-26T00:00:00Z" };

/** 단독판 모드(GET /v1/mode) — 기능 화면(HomePage)이 이걸 읽고서야 그려지므로 작업 공간이 있는 시나리오에 깐다. */
const MODE = { "GET /v1/mode": { mode: "standalone" } };

/** 섹션 메뉴(@wooo-jin/ui LinkTabs): nav 안의 링크, 지금 섹션은 aria-current="page". */
const tabs = () => within(screen.getByRole("navigation", { name: "atlas 섹션" }));

/** 기능 하나(pages/features/api.ts 의 Feature) — 필요한 것만 덮어쓴다. */
const feature = (over: Partial<Feature> = {}): Feature => ({
  id: "orders", name: "주문", named: true, nameBy: "ai", line: "주문을 받아 저장한다", words: ["order"], areaId: "sales", areaName: "판매",
  main: "be:POST /orders", routes: [{ key: "be:POST /orders", label: "POST /orders", target: "be:src/routes/orders.ts", callers: 1 }],
  journeys: null, sources: ["shop"], files: ["shop:src/a.ts"], tables: null, cards: ["c1"], owners: null, changes: 2, window: "90d", people: null, mainTables: null, ...over,
});

function Where() {
  const { pathname, search } = useLocation();
  return <output data-testid="where">{`${pathname}${search}`}</output>;
}

describe("app shell", () => {
  it("shows one section 기능 (결정 17: 묻기는 기능 화면 위 창) and answers belong to it", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    const first = renderApp("/");
    expect(screen.getByRole("heading", { level: 1, name: "기능" })).toBeInTheDocument();
    const links = tabs().getAllByRole("link");
    expect(links.map((t) => t.textContent)).toEqual(["기능"]);
    expect(links[0]).toHaveAttribute("aria-current", "page");
    expect(links[0]).toHaveAttribute("href", "/");
    first.unmount();

    // 답 화면도 기능 구역 — 작업 공간이 없으면 공용 빈 상태가 첫 사용 카드(/)로 보낸다
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    renderApp("/answers/t1");
    expect(await screen.findByRole("heading", { level: 1, name: "기능" })).toBeInTheDocument();
    expect(tabs().getByRole("link", { name: "기능" })).toHaveAttribute("aria-current", "page");
    expect(await screen.findByText("아직 모은 자료가 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "첫 사용 이어 하기" })).toHaveAttribute("href", "/");
  });

  it("draws 'atlas 설정' (PageActions); settings keep the section menu with nothing current (policy 20 §4)", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    renderApp("/");
    expect(screen.getByRole("link", { name: "atlas 설정" })).toHaveAttribute("href", "/settings");

    fireEvent.click(screen.getByRole("link", { name: "atlas 설정" }));
    expect(await screen.findByRole("heading", { level: 1, name: "atlas 설정" })).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: "atlas 설정" })).toBeNull();
    const links = tabs().getAllByRole("link");
    expect(links.map((t) => t.textContent)).toEqual(["기능"]);
    expect(links.filter((l) => l.getAttribute("aria-current") === "page")).toEqual([]);
  });

  it("remembers the section's last address; while in it the tab goes back to its first screen", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    renderApp("/features/orders?run=r1");
    // 기능 페이지도 기능 섹션 — 그 섹션의 지금 탭은 처음 화면(/)으로 돌아간다
    await screen.findByRole("heading", { level: 1, name: "기능" });
    expect(tabs().getByRole("link", { name: "기능" })).toHaveAttribute("aria-current", "page");
    expect(tabs().getByRole("link", { name: "기능" })).toHaveAttribute("href", "/");
    // 섹션 밖(설정)으로 나가면 기능 탭은 마지막 주소로 돌아간다
    fireEvent.click(screen.getByRole("link", { name: "atlas 설정" }));
    await screen.findByRole("heading", { level: 1, name: "atlas 설정" });
    expect(tabs().getByRole("link", { name: "기능" })).toHaveAttribute("href", "/features/orders?run=r1");
  });

  it("draws no section badges: 기능 has nothing to count (no review-queue read either)", async () => {
    const calls = mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [], "GET /v1/workspaces/ws1/features": { features: [feature()] },
      "GET /v1/workspaces/ws1/review-queue/counts": { counts: { recheck: 2, conflicts: 1, unreviewed: 5, questions: 0 } },
    });
    renderApp("/");
    await screen.findByRole("link", { name: /주문/ });
    expect(tabs().getAllByRole("link").map((l) => l.textContent)).toEqual(["기능"]);
    expect(calls.some((c) => c.url.includes("review-queue"))).toBe(false);
  });

  it("the home screen lists features first; with the first-use card it shows the card instead", async () => {
    mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [],
      "GET /v1/workspaces/ws1/features": { features: [feature(), feature({ id: "refunds", name: "환불", line: "돌려준 돈을 처리한다", words: ["refund"] })] },
    });
    const first = renderApp("/");
    expect(await screen.findByRole("link", { name: /주문/ })).toHaveAttribute("href", "/features/orders");
    expect(screen.getByRole("link", { name: /환불/ })).toHaveAttribute("href", "/features/refunds");
    first.unmount();

    mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/today-cards?detail=1&ws=ws1": [{
        id: "setup", kind: "todo", title: "첫 사용", rows: [], more: { label: "모두 보기", href: "/" },
        onboarding: { text: "atlas 첫 사용 1/3 · 맥 연결", actionLabel: "이어 하기", href: "/", step: 1, of: 3, stepTitle: "맥 연결", stepText: "맥이 아직 연결되지 않았어요" },
        asOf: "2026-11-27T09:00:00+09:00",
      }],
      "GET /v1/workspaces/ws1/features": { features: [feature()] },
    });
    renderApp("/");
    expect(await screen.findByText("맥이 아직 연결되지 않았어요")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /주문/ })).toBeNull();
  });

  it("puts the workspace badge next to the title on section screens and switches workspaces from it", async () => {
    mockApi({ ...MODE, "GET /v1/workspaces": { workspaces: [WS, WS2] }, "GET /v1/today-cards?detail=1&ws=ws1": [], "GET /v1/workspaces/ws1/features": { features: [] } });
    renderApp("/");
    const badge = await screen.findByRole("button", { name: "작업 공간 바꾸기, 지금 Acme Shop" });
    fireEvent.click(badge);
    expect(await screen.findByRole("menuitem", { name: "작업 공간 관리" })).toHaveAttribute("href", "/settings/collect");
  });

  it("keeps the feature list and an answer on one 1440 frame (AppFrame width today) so the bar's right end stays put (policy 20 §7 rev 3)", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    const first = renderApp("/");
    expect(first.container.querySelector(".fg-frame")).toHaveClass("fg-frame--today");
    first.unmount();
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    const { container } = renderApp("/answers/t1");
    await screen.findByText("아직 모은 자료가 없어요");
    expect(container.querySelector(".fg-frame")).toHaveClass("fg-frame--today");
    expect(container.querySelector(".fg-frame")).not.toHaveClass("fg-frame--default");
  });

  it("separates a load failure from the empty state", async () => {
    mockApi({ "GET /v1/workspaces": () => ({ status: 403, body: { error: "owner only" } }) });
    renderApp("/");
    expect(await screen.findByText("불러오지 못했어요")).toBeInTheDocument();
  });

  it("answers an unknown address with 기능 목록으로", () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] } });
    renderApp("/nowhere");
    expect(screen.getByText("찾는 화면이 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "기능 목록으로" })).toHaveAttribute("href", "/");
  });
});

describe("command palette (⌘K, standalone AppFrame)", () => {
  const palette = () => screen.findByRole("dialog", { name: "명령" });

  it("opens from the top bar button and Ctrl+K and moves to the chosen screen", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    renderApp("/");
    fireEvent.click(screen.getByRole("button", { name: /^명령/ }));
    const dialog = within(await palette());
    expect(dialog.getAllByRole("option").map((o) => o.textContent)).toEqual(expect.arrayContaining(["기능 목록", "atlas 설정"]));
    // 없앤 화면(지도·지식·오늘)과 묻기(기능 화면 위 창으로 합침)의 명령은 없다
    expect(dialog.queryByRole("option", { name: /제품 지도|정책 찾기|영향 분석|묻기/ })).toBeNull();
    fireEvent.keyDown(window, { key: "k", code: "KeyK", ctrlKey: true });
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "명령" })).toBeNull());

    fireEvent.keyDown(window, { key: "k", code: "KeyK", ctrlKey: true });
    const input = within(await palette()).getByRole("combobox");
    fireEvent.change(input, { target: { value: "atlas 설정" } });
    fireEvent.keyDown(input, { key: "Enter" });
    expect(await screen.findByRole("heading", { level: 1, name: "atlas 설정" })).toBeInTheDocument();
    expect(screen.queryByRole("dialog", { name: "명령" })).toBeNull();
  });

  it("lists the workspace's features (to their pages) and runs 지금 모으기", async () => {
    const calls = mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [],
      "GET /v1/workspaces/ws1/features": { features: [feature(), feature({ id: "refunds", name: "환불" })] },
      "POST /v1/workspaces/ws1/collect/now": { run: { state: "collect", upload: false, startedAt: "x" } },
    });
    renderApp("/");
    fireEvent.click(screen.getByRole("button", { name: /^명령/ }));
    const dialog = within(await palette());
    expect(await dialog.findByRole("option", { name: "주문" })).toHaveAttribute("href", "/features/orders");
    expect(dialog.getByRole("option", { name: "환불" })).toHaveAttribute("href", "/features/refunds");
    fireEvent.click(dialog.getByRole("option", { name: /지금 모으기/ }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url === "/v1/workspaces/ws1/collect/now")).toBe(true));
  });

  it("finds a feature by the other words of its API paths (aliases: Register, Sign up)", async () => {
    mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [],
      "GET /v1/workspaces/ws1/features": { features: [feature(), feature({ id: "auth", name: "Authentication", named: false, nameBy: "path", line: "", words: [], areaName: "", aliases: ["Log in", "Register", "Sign up"] })] },
    });
    renderApp("/");
    fireEvent.click(screen.getByRole("button", { name: /^명령/ }));
    const dialog = within(await palette());
    await dialog.findByRole("option", { name: "Authentication" });
    for (const q of ["register", "sign up"]) {
      fireEvent.change(dialog.getByRole("combobox"), { target: { value: q } });
      expect(await dialog.findByRole("option", { name: "Authentication" })).toHaveAttribute("href", "/features/auth");
      expect(dialog.queryByRole("option", { name: "주문" })).toBeNull();
    }
  });

  it("finds features not in the command list and 주의할 규칙 (cards that a feature holds) with the existing search API (QA-12)", async () => {
    const card = (id: string, kind: string, title: string) => ({ id, kind, title, body: null, grade: "code", status: "unreviewed", conflict: false, origin: "", snapshotGroup: "", createdAt: "", updatedAt: "", areaId: "admin" });
    // 명령에는 42개까지만 — 43번째 기능부터는 검색 구역 "기능"이 받는다
    const many = Array.from({ length: 42 }, (_, i) => feature({ id: `f${i}`, name: `기능${i}`, line: "", words: [], areaName: "", cards: null }));
    const late = feature({ id: "ship", name: "배송 추적", line: "배송 상태를 알려 준다", words: ["delivery"], areaName: "물류", cards: null });
    mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [],
      "GET /v1/workspaces/ws1/features": { features: [...many, feature({ id: "roles", name: "권한", cards: ["c7", "c8"] }), late] },
      // 서버 q 는 한 덩이 부분일치라 "delete role" 은 0건 — 가장 긴 낱말로 묻고 나머지 낱말은 앱이 거른다
      "GET /v1/workspaces/ws1/cards?q=delete+role": { cards: [] },
      "GET /v1/workspaces/ws1/cards?q=delete": { cards: [card("c7", "policy", "delete: id === ROOT_ROLE_ID → error"), card("q1", "question", "Who deletes roles?"), card("c8", "policy", "DeleteDto: files validates ArrayMaxSize")] },
    });
    renderApp("/");
    fireEvent.click(screen.getByRole("button", { name: /^명령/ }));
    const dialog = within(await palette());
    fireEvent.change(dialog.getByRole("combobox"), { target: { value: "delete role" } });
    const hit = await dialog.findByRole("option", { name: /ROOT_ROLE_ID/ });
    // 카드는 그 카드가 든 기능 페이지로 — 종류와 기능 이름을 보조글로
    expect(hit).toHaveAttribute("href", "/features/roles");
    expect(hit).toHaveTextContent("정책 · 권한");
    // 어느 기능에도 안 든 카드(q1)와 낱말이 다 안 맞는 카드(c8)는 안 나온다
    expect(dialog.queryByRole("option", { name: /Who deletes roles\?/ })).toBeNull();
    expect(dialog.queryByRole("option", { name: /DeleteDto/ })).toBeNull();

    fireEvent.change(dialog.getByRole("combobox"), { target: { value: "delivery" } });
    expect(await dialog.findByRole("option", { name: /배송 추적/ })).toHaveAttribute("href", "/features/ship");
    expect(dialog.queryByRole("option", { name: /기능1/ })).toBeNull();
    // 업무 영역 구역은 없어졌다 — 영역 이름만으로는 영역 화면이 아니라 그 영역의 기능이 나온다
    fireEvent.change(dialog.getByRole("combobox"), { target: { value: "물류" } });
    const area = await dialog.findByRole("option", { name: /배송 추적/ });
    expect(area).toHaveAttribute("href", "/features/ship");
    expect(dialog.queryByRole("option", { name: /^물류$/ })).toBeNull();
  });

  it("does not repeat same-named features: identical ones once, same name in other areas with the area to tell apart (QA-12)", async () => {
    mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [],
      "GET /v1/workspaces/ws1/features": { features: [
        feature({ id: "l1", name: "목록", areaName: "주문", cards: null }), feature({ id: "l2", name: "목록", areaName: "회원", cards: null }),
        feature({ id: "l3", name: "목록", areaName: "회원", cards: null }),
      ] },
    });
    renderApp("/");
    fireEvent.click(screen.getByRole("button", { name: /^명령/ }));
    const dialog = within(await palette());
    await dialog.findByRole("option", { name: "목록 · 주문" });
    const names = dialog.getAllByRole("option", { name: /^목록/ }).map((o) => o.textContent);
    expect(names).toEqual(["목록 · 주문", "목록 · 회원"]);
    expect(dialog.getByRole("option", { name: "목록 · 회원" })).toHaveAttribute("href", "/features/l2");
    // 검색해도 명령이 하나로 친 같은 기능(l3)을 검색 구역에서 되살리지 않는다
    fireEvent.change(dialog.getByRole("combobox"), { target: { value: "목록" } });
    await new Promise((done) => setTimeout(done, 400));
    expect(dialog.getAllByRole("option").map((o) => o.getAttribute("href")).filter((h) => h?.startsWith("/features/"))).toEqual(["/features/l1", "/features/l2"]);
  });
});

describe("old addresses (decision 11)", () => {
  const orders = feature();
  const refunds = feature({ id: "refunds", name: "환불", routes: [{ key: "be:POST /refunds", label: "POST /refunds", target: "be:src/routes/refunds.ts#create", callers: 1 }], main: "be:POST /refunds", files: ["shop:src/b.ts"], cards: ["c2"] });

  it("says where each old address goes (legacyPlace)", () => {
    // 지도·지식·오늘의 처음 화면과 업무 영역·컴포넌트처럼 기능으로 옮길 수 없는 것은 기능 목록
    for (const [path, search] of [["/map", ""], ["/map", "?names=code&unit=repo"], ["/map/areas", ""], ["/map/tour", ""], ["/map/area/a1", ""], ["/map/component/c1", "?tab=impact"], ["/map/system/all", "?tab=flow"],
      ["/knowledge", ""], ["/knowledge", "?tab=ask"], ["/today", ""], ["/code", "?group=area"], ["/impact", "?run=r9"], ["/review", "?tab=questions"], ["/flow", ""], ["/flow", "?view=area&area=pay"]] as const) {
      expect(legacyPlace(path, search), `${path}${search}`).toEqual({ href: "/" });
    }
    // 코드 대상은 그 대상이 든 기능 페이지로(분석 ?run= 은 그대로)
    expect(legacyPlace("/map/file/shop%3Asrc%2Fa.ts", "?tab=impact&run=r9")).toEqual({ target: "shop:src/a.ts", run: "r9" });
    expect(legacyPlace("/map/file/shop%3Asrc%2Fa.ts", "")).toEqual({ target: "shop:src/a.ts", run: null });
    expect(legacyPlace("/map/route/be%3APOST%20%2Forders", "")).toEqual({ target: "be:POST /orders", run: null });
    expect(legacyPlace("/code/file/shop%3Asrc%2Fa.ts", "")).toEqual({ target: "shop:src/a.ts", run: null });
    expect(legacyPlace("/map/entry/route%3Abe%3APOST%20%2Forders", "")).toEqual({ target: "be:POST /orders", run: null });
    expect(legacyPlace("/flow", "?view=trace&route=be%3APOST%20%2Forders")).toEqual({ target: "be:POST /orders", run: null });
    expect(legacyPlace("/flow", "?file=shop%3Asrc%2Fa.ts")).toEqual({ target: "shop:src/a.ts", run: null });
    // 카드는 그 카드가 든 기능으로
    expect(legacyPlace("/knowledge", "?card=c1")).toEqual({ card: "c1" });
    expect(legacyPlace("/knowledge", "?tab=ask&card=c1")).toEqual({ card: "c1" });
    expect(legacyPlace("/cards", "?card=k1&kind=policy")).toEqual({ card: "k1" });
    // 설정·운영으로 간 것
    expect(legacyPlace("/sources", "")).toEqual({ href: "/settings/collect" });
    expect(legacyPlace("/sources", "?new=workspace")).toEqual({ href: "/settings/collect?new=1" });
    expect(legacyPlace("/settings/eval", "?run=x")).toEqual({ href: "/ops/eval?run=x" });
    expect(legacyPlace("/settings/eval", "")).toEqual({ href: "/ops/eval" });
  });

  it("finds the feature that holds the code or card (legacyTarget); not found → the feature list", () => {
    const list = [orders, refunds];
    expect(legacyTarget({ href: "/settings/collect?new=1" }, list)).toBe("/settings/collect?new=1");
    expect(legacyTarget({ target: "shop:src/a.ts", run: null }, list)).toBe("/features/orders");
    expect(legacyTarget({ target: "shop:src/a.ts", run: "r9" }, list)).toBe("/features/orders?run=r9");
    expect(legacyTarget({ target: "be:POST /refunds", run: null }, list)).toBe("/features/refunds");
    expect(legacyTarget({ target: "be:src/routes/refunds.ts#create", run: "r1" }, list)).toBe("/features/refunds?run=r1");
    expect(legacyTarget({ target: "shop:src/none.ts", run: "r9" }, list)).toBe("/");
    expect(legacyTarget({ card: "c2" }, list)).toBe("/features/refunds");
    expect(legacyTarget({ card: "zzz" }, list)).toBe("/");
    expect(legacyTarget({ card: "c1" }, [])).toBe("/");
  });

  it("replaces an old map/today address with the feature list (no lookup needed)", async () => {
    mockApi({ ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [], "GET /v1/workspaces/ws1/features": { features: [feature()] } });
    renderApp("/map?names=code&unit=repo", <Where />);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/"));
    expect(await screen.findByRole("heading", { level: 1, name: "기능" })).toBeInTheDocument();
  });

  it("replaces an old card address with the feature page that holds the card", async () => {
    mockApi({ ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/workspaces/ws1/features": { features: [feature(), feature({ id: "refunds", name: "환불", cards: ["c2"] })] } });
    renderApp("/knowledge?card=c2", <Where />);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/features/refunds"));
  });

  it("replaces an old code address with the feature page, keeping ?run=", async () => {
    mockApi({ ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/workspaces/ws1/features": { features: [feature()] } });
    renderApp("/map/file/shop%3Asrc%2Fa.ts?tab=impact&run=r9", <Where />);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/features/orders?run=r9"));
  });

  it.each([
    ["/ask", "/"],
    ["/ask/t1", "/answers/t1"],
    ["/ask/a%20b", "/answers/a%20b"],
  ])("replaces the old ask address %s with %s (결정 17: 묻기는 기능 화면 안)", async (from, to) => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    renderApp(from, <Where />);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe(to));
  });

  it("an old /ask?q= link asks on the answer screen (/answers?q=), keeping the question", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    renderApp(`/ask?q=${encodeURIComponent("주문은 어떻게 저장되나")}`, <Where />);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe(`/answers?q=${encodeURIComponent("주문은 어떻게 저장되나")}`));
  });

  it("replaces the old address in place", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] } });
    renderApp("/sources?new=workspace", <Where />);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect?new=1"));
  });
});

/** 화면별 본문 폭 — 화면 종류 2가지(app/screen-width.ts: 기능·묻기·평가 split · 나머지 default), 정책 20 §7 · QA-27·28 · 셸 점검 2026-12-02. */
describe("screen widths (package Page)", () => {
  const cases: Array<[string, string]> = [
    ["/", "fg-page--split"], // 기능 목록: 1440
    ["/features/orders", "fg-page--split"],
    ["/ask", "fg-page--split"], // 옛 묻기 주소는 기능 목록으로 넘어간다
    ["/map", "fg-page--split"], // 없앤 화면은 기능 목록으로 넘어간다
    ["/knowledge", "fg-page--split"],
    ["/settings", "fg-page--default"],
    ["/settings/collect", "fg-page--default"],
    ["/settings/noise", "fg-page--default"],
    ["/settings/ai", "fg-page--default"], // 설정 하위 화면끼리 같은 폭(QA-27)
    ["/settings/export", "fg-page--default"],
    ["/ops/eval", "fg-page--split"],
  ];
  it.each(cases)("%s → %s, one h1, centred (not in-shell)", async (path, width) => {
    mockApi({ ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1&ws=ws1": [], "GET /v1/workspaces/ws1/features": { features: [feature()] } });
    renderApp(path);
    await screen.findAllByRole("heading", { level: 1 });
    await waitFor(() => expect(document.querySelector(".fg-page")).toHaveClass(width));
    expect(document.querySelectorAll(".fg-page")).toHaveLength(1);
    expect(document.querySelector(".fg-page")).not.toHaveClass("fg-page--in-shell");
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("the first-use card at '/' sits in the same 1440 frame as the feature list (no width jump when it is done, oss-r7 S14)", async () => {
    mockApi({
      ...MODE, "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/today-cards?detail=1&ws=ws1": [{
        id: "setup", kind: "todo", title: "첫 사용", rows: [], more: { label: "모두 보기", href: "/" },
        onboarding: { text: "atlas 첫 사용 1/3 · 맥 연결", actionLabel: "이어 하기", href: "/", step: 1, of: 3, stepTitle: "맥 연결", stepText: "맥이 아직 연결되지 않았어요" },
        asOf: "2026-11-27T09:00:00+09:00",
      }],
    });
    renderApp("/");
    await screen.findByText("맥이 아직 연결되지 않았어요");
    await waitFor(() => expect(document.querySelector(".fg-page")).toHaveClass("fg-page--split"));
    // 머리줄 '설정' 버튼이 다른 화면과 같이 있다
    expect(screen.getByRole("link", { name: "atlas 설정" })).toBeInTheDocument();
  });

  it("settings sub-screens get ← to the hub; the hub and section roots have none (A10)", async () => {
    mockApi({ ...MODE, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/today-cards?detail=1": [] });
    renderApp("/settings/ai");
    expect(await screen.findByRole("link", { name: "atlas 설정" })).toHaveAttribute("href", "/settings");
    fireEvent.click(screen.getByRole("link", { name: "atlas 설정" }));
    await screen.findByRole("heading", { level: 1, name: "atlas 설정" });
    expect(document.querySelector(".fg-page__back")).toBeNull();
  });
});

describe("sections", () => {
  it("has one section (manifest nav.items) and maps 기능 페이지·답 to 기능", async () => {
    const { SECTIONS, sectionOf, isSectionRoot, titleFor } = await import("../sections");
    expect(SECTIONS.map((s) => [s.id, s.label, s.path])).toEqual([["features", "기능", "/"]]);
    expect(sectionOf("/")?.id).toBe("features");
    expect(sectionOf("/features/orders")?.id).toBe("features");
    expect(sectionOf("/answers")?.id).toBe("features");
    expect(sectionOf("/answers/t1")?.id).toBe("features");
    for (const gone of ["/ask", "/ask/t1", "/answersx", "/map", "/map/tour", "/knowledge", "/today", "/settings", "/ops/eval"]) { expect(sectionOf(gone), gone).toBeNull(); }
    expect(isSectionRoot("/")).toBe(true);
    expect(isSectionRoot("/features/orders")).toBe(false);
    expect(isSectionRoot("/answers/t1")).toBe(false);
    expect(titleFor("/features/orders")).toBe("기능");
    expect(titleFor("/answers/t1")).toBe("기능");
    expect(titleFor("/map")).toBe("찾을 수 없음");
    expect(titleFor("/knowledge")).toBe("찾을 수 없음");
  });
});

describe("backFor (standalone ←)", () => {
  it("maps deeper paths to the step above", async () => {
    const { backFor } = await import("../sections");
    expect(backFor("/settings/noise")).toEqual({ href: "/settings", label: "atlas 설정" });
    expect(backFor("/settings/collect/ws1")).toEqual({ href: "/settings/collect", label: "수집" });
    expect(backFor("/features/orders")).toEqual({ href: "/", label: "기능" });
    // 답은 기능 목록 위 단계(묻기 구역이 없다)
    expect(backFor("/answers/t1")).toEqual({ href: "/", label: "기능" });
    expect(backFor("/ask/t1")).toBeNull();
    expect(backFor("/ops/eval", "?run=r1")).toEqual({ href: "/ops/eval", label: "평가" });
    // 없앤 지도 아래 경로에는 ← 가 없다(그 주소는 옛 주소 넘김이 받는다)
    expect(backFor("/map/file/x")).toBeNull();
    expect(backFor("/map/areas")).toBeNull();
    for (const root of ["/", "/settings", "/ops/eval"]) { expect(backFor(root)).toBeNull(); }
  });
});
