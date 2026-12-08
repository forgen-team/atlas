import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import { openPageMenu } from "@/src/test/menu";
import type { Feature, FeatureGroup } from "../api";
import { featureApi, ORDERS } from "./fixtures";

const feature = (id: string, name: string): Feature => ({ ...ORDERS, id, name, line: `${name}을 한다` });
const FEATURES = [feature("cart", "장바구니"), feature("orders", "주문"), feature("pay", "결제"), feature("coupon", "쿠폰"), feature("login", "로그인"), feature("signup", "가입")];
const GROUPS: FeatureGroup[] = [
  { id: "g1", name: "주문·결제", line: "물건을 사고 돈을 내요.", steps: [{ id: "cart", weak: true }, { id: "orders" }, { id: "pay", after: "orders", table: "주문" }], other: ["coupon"] },
  { id: "g2", name: "가입·로그인", line: "계정을 만들고 들어와요.", steps: [], other: ["signup", "login"] },
];
const list = { features: FEATURES, namedAt: "2026-12-01T00:00:00Z", groups: GROUPS, groupedAt: "2026-12-03T00:00:00Z" };

describe("기능 목록 업무 묶음 `/`", () => {
  it("묶음 목록(이름·기능 수)과 고른 묶음의 기능을 일 순서대로, 순서를 모르는 기능은 맨 뒤 '그 밖의 기능'에 둔다", async () => {
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features": list }));
    renderApp("/");
    const nav = await screen.findByRole("navigation", { name: "업무 묶음" });
    expect(within(nav).getByRole("link", { name: /주문·결제\s*4/ })).toHaveAttribute("aria-current", "page");
    expect(within(nav).getByRole("link", { name: /가입·로그인\s*2/ })).toHaveAttribute("href", "/?g=g2");
    expect(await screen.findByRole("heading", { name: "주문·결제" })).toBeInTheDocument();
    const order = screen.getByRole("list", { name: "일 순서" });
    // 코드 호출로 순서가 확인된 단계만 번호를 달고 앞에, 근거가 없는 단계는 번호 없이 뒤에('순서 추정' 꼬리표 없음)
    expect(within(order).getAllByRole("link").map((a) => a.textContent?.split("을 한다")[0])).toEqual(["주문주문", "결제결제", "장바구니장바구니"]);
    expect(within(order).getAllByRole("listitem").map((li) => li.firstElementChild?.textContent)).toEqual(["1", "2", "·"]);
    expect(within(order).queryByText("순서 추정")).toBeNull();
    expect(within(order).getByRole("link", { name: /결제/ })).toHaveAttribute("title", "주문이(가) 쓴 주문을(를) 읽어요");
    expect(within(screen.getByRole("list", { name: "그 밖의 기능" })).getByRole("link", { name: /쿠폰/ })).toHaveAttribute("href", "/features/coupon");
  });

  it("묶음을 고르면 주소(?g=)에 남고 그 묶음을 보인다 — 순서가 없는 묶음은 '그 밖의 기능' 머리 없이", async () => {
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features": list }));
    renderApp("/?g=g2");
    expect(await screen.findByRole("heading", { name: "가입·로그인" })).toBeInTheDocument();
    expect(screen.queryByRole("list", { name: "일 순서" })).toBeNull();
    expect(screen.queryByRole("heading", { name: "그 밖의 기능" })).toBeNull();
    fireEvent.click(within(screen.getByRole("navigation", { name: "업무 묶음" })).getByRole("link", { name: /주문·결제/ }));
    expect(await screen.findByRole("heading", { name: "주문·결제" })).toBeInTheDocument();
  });

  it("찾기는 맨 위 묻기 창에서 — 묶음과 상관없이 모든 기능에서 찾고, 누르면 그 기능 페이지(묶음 칸은 그대로)", async () => {
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features": list, "GET /v1/workspaces/ws1/features/login": { ...feature("login", "로그인"), chart: null, impact: null, rules: [] } }));
    renderApp("/");
    await screen.findByRole("heading", { name: "주문·결제" });
    expect(screen.queryByRole("searchbox", { name: "기능 찾기" })).toBeNull();
    const box = screen.getByRole("searchbox", { name: "무엇이든 묻기" });
    fireEvent.change(box, { target: { value: "로그인" } });
    const found = within(document.getElementById(box.getAttribute("aria-controls")!)!).getByRole("region", { name: "기능" });
    // 다른 묶음(가입·로그인)의 기능도 찾는다
    const link = within(found).getByRole("link", { name: /로그인/ });
    expect(link).toHaveAttribute("href", "/features/login");
    fireEvent.click(link);
    // 기능 페이지에서는 그 기능이 든 묶음이 표시된다
    await waitFor(() => expect(within(screen.getByRole("navigation", { name: "업무 묶음" })).getByRole("link", { name: /가입·로그인/ })).toHaveAttribute("aria-current", "page"));
  });

  it("묶음 고치기: 이름을 바꾸고 기능을 다른 묶음으로 옮긴다", async () => {
    const calls = mockApi(featureApi({
      "GET /v1/workspaces/ws1/features": list,
      "PATCH /v1/workspaces/ws1/features/groups/g1": { ok: true },
      "PUT /v1/workspaces/ws1/features/coupon/group": { ok: true },
    }));
    renderApp("/");
    await screen.findByRole("heading", { name: "주문·결제" });
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "묶음 고치기" }));
    const name = screen.getByRole("textbox", { name: "묶음 이름" });
    fireEvent.change(name, { target: { value: "구매" } });
    fireEvent.click(screen.getByRole("button", { name: "저장" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PATCH")?.body).toEqual({ name: "구매" }));
    fireEvent.change(screen.getByRole("combobox", { name: "쿠폰 묶음" }), { target: { value: "g2" } });
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ group: "g2" }));
  });

  it("묶음이 아직 없으면 기능 목록 하나와 [AI로 업무 묶음 만들기] — 묶기가 끝나면 새로고침 없이 왼쪽에 묶음이 그려진다", async () => {
    let grouped = false;
    const calls = mockApi(featureApi({
      "GET /v1/workspaces/ws1/features": () => ({ body: grouped ? list : { features: FEATURES, namedAt: "x" } }),
      "POST /v1/workspaces/ws1/features/groups": () => { grouped = true; return { body: { groups: 2 } }; },
    }));
    renderApp("/");
    await screen.findByRole("link", { name: /장바구니/ });
    expect(screen.queryByRole("navigation", { name: "업무 묶음" })).toBeNull();
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "AI로 업무 묶음 만들기" }));
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/features/groups"))).toBe(true));
    expect(await screen.findByRole("navigation", { name: "업무 묶음" })).toBeInTheDocument();
    expect(await screen.findByRole("heading", { name: "주문·결제" })).toBeInTheDocument();
  });

  it("이름 붙이기가 끝나면 새로고침 없이 업무 이름으로 다시 그린다", async () => {
    let named = false;
    mockApi(featureApi({
      "GET /v1/workspaces/ws1/features": () => ({ body: { features: named ? FEATURES : FEATURES.map((f) => ({ ...f, name: f.id })), namedAt: named ? "x" : "" } }),
      "POST /v1/workspaces/ws1/features/names": () => { named = true; return { body: { names: 6 } }; },
    }));
    renderApp("/");
    await screen.findByRole("link", { name: /cart/ });
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "AI로 업무 이름 짓기" }));
    expect(await screen.findByRole("link", { name: /장바구니/ })).toBeInTheDocument();
  });

  it("묶기 요청이 실패로 끝나도(시간 초과 등) 서버가 저장했으면 바로 묶음을 그린다", async () => {
    let grouped = false;
    mockApi(featureApi({
      "GET /v1/workspaces/ws1/features": () => ({ body: grouped ? list : { features: FEATURES, namedAt: "x" } }),
      "POST /v1/workspaces/ws1/features/groups": () => { grouped = true; return { status: 504, body: { error: "timeout" } }; },
    }));
    renderApp("/");
    await screen.findByRole("link", { name: /장바구니/ });
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "AI로 업무 묶음 만들기" }));
    expect(await screen.findByRole("navigation", { name: "업무 묶음" })).toBeInTheDocument();
  });

  it("Witems(읽기 전용)에서 묶음이 없으면 맥에서 묶으라는 안내 한 줄 — 묶기 버튼은 없다", async () => {
    mockApi(featureApi({ "GET /v1/mode": { mode: "witems", readOnly: true }, "GET /v1/workspaces/ws1/features": { features: FEATURES, namedAt: "x" } }));
    renderApp("/");
    await screen.findByRole("link", { name: /장바구니/ });
    expect(await screen.findByRole("note")).toHaveTextContent("맥 atlas 에서 [AI로 업무 묶음 만들기]를 누르면 여기에 업무 묶음이 보여요");
    expect(screen.queryByRole("menuitem", { name: "AI로 업무 묶음 만들기" })).toBeNull();
  });

  it("Witems 에서 묶음이 있으면 안내 없이 묶음을 그린다", async () => {
    mockApi(featureApi({ "GET /v1/mode": { mode: "witems", readOnly: true }, "GET /v1/workspaces/ws1/features": list }));
    renderApp("/");
    expect(await screen.findByRole("navigation", { name: "업무 묶음" })).toBeInTheDocument();
    expect(screen.queryByText(/맥 atlas 에서/)).toBeNull();
  });
});
