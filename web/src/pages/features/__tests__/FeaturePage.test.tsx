import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import type { PackFlow } from "@/src/pages/ask/api";
import type { FeatureDetail, FeatureImpact } from "../api";
import { featureApi, ORDERS } from "./fixtures";

const step = (id: string, label: string, parent?: string) => ({ id, parent, kind: "function" as const, label, source: "be", sub: "src/routes/orders.ts" });
const SHOWN: PackFlow = { start: "be:POST /orders", label: "POST /orders", more: 2, steps: [step("a", "createOrder"), step("b", "saveOrder", "a")] };
const FULL: PackFlow = { ...SHOWN, more: 0, steps: [...SHOWN.steps, step("c", "chargeCard", "b"), step("d", "sendReceipt", "b")] };

describe("기능 페이지 `/features/:id`", () => {
  it("흐름도가 숨긴 단계는 다른 화면으로 가지 않고 같은 자리에서 펼친다", async () => {
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": { ...ORDERS, chart: SHOWN, chartFull: FULL } }));
    renderApp("/features/orders");
    const more = await screen.findByRole("button", { name: "호출 2개 더 보기" });
    expect(screen.queryByText("chargeCard")).toBeNull();
    fireEvent.click(more);
    expect(await screen.findByText("chargeCard")).toBeInTheDocument();
    expect(screen.getByText("sendReceipt")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /호출 \d+개 더 보기/ })).toBeNull();
    expect(screen.queryByRole("link", { name: /지도/ })).toBeNull();
  });

  it("흐름도 상자는 같은 주인의 두 메서드를 구별하고, 어느 줄도 잘라 내지 않는다 — 낱말 경계에서 접는다 (감사 S3·r7 S3)", async () => {
    const flow: PackFlow = { start: "be:POST /orders", label: "POST /orders", more: 0, steps: [
      step("a", "OrderController.create"), step("b", "TokenService.issueAccessToken", "a"), step("c", "TokenService.issueRefreshToken", "b"),
      { id: "d", parent: "c", kind: "table", label: "order_tokens", source: "be", sub: "src/orders/token.entity.ts" },
    ] };
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": { ...ORDERS, chart: flow, chartFull: flow } }));
    renderApp("/features/orders");
    const access = await screen.findByText("issueAccessToken");
    const refresh = screen.getByText("issueRefreshToken");
    for (const el of [access, refresh]) {
      expect(el).toHaveAttribute("data-flow-name");
      // 자르지 않는다(한 줄 자르기·두 줄 자르기 모두 없음) — 길면 상자가 늘어난다
      expect(el).not.toHaveClass("truncate");
      expect(el).not.toHaveClass("line-clamp-2");
    }
    // 주인(클래스)도 자기 줄에서 낱말 경계로 접힌다("Token" + "Service") — 종류 줄에 끼워 잘라 내지 않는다
    const owners = [...document.querySelectorAll("[data-flow-owner]")].filter((el) => el.textContent === "TokenService");
    expect(owners).toHaveLength(2);
    for (const el of owners) {
      expect(el.querySelector("wbr")).not.toBeNull();
      expect(el).not.toHaveClass("truncate");
    }
    // 상자 안 어디에도 자르는 클래스가 없다
    const box = access.closest("button")!;
    expect(box.querySelector(".truncate, .line-clamp-2")).toBeNull();
    // 표·파일 이름은 나누지 않는다
    expect(screen.getByText("order_tokens")).toHaveAttribute("data-flow-name");
    expect(access.closest("button")).toHaveAttribute("title", "TokenService.issueAccessToken\nsrc/routes/orders.ts");
  });

  it("기능 설명이 있으면 요약과 묻는 꼴 소제목별 설명을 보이고, 한 화면 설명은 읽지 않는다", async () => {
    const withJourney: FeatureDetail = {
      ...ORDERS,
      journeys: [{ id: "j1", name: "주문 저장", file: "fe:src/Order.vue", routes: ["be:POST /orders"] }],
      explanation: { summary: "주문을 받아 저장하는 기능이에요.", generatedAt: "2026-12-20T00:00:00Z",
        sections: [{ q: "언제 막혀요?", text: "재고가 없으면 주문을 막아요.", journeys: ["j1"], locations: [] }] },
    };
    const calls = mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": withJourney }));
    renderApp("/features/orders");
    expect(await screen.findByText("주문을 받아 저장하는 기능이에요.")).toBeInTheDocument();
    expect(screen.getByRole("heading", { name: "언제 막혀요?" })).toBeInTheDocument();
    expect(screen.getByText("재고가 없으면 주문을 막아요.")).toBeInTheDocument();
    expect(screen.queryByText(/화면을 따라가면/)).toBeNull();
    // 요약이 머리말 한 줄을 대신한다(같은 요약을 두 번 보이지 않게)
    expect(screen.queryByText("주문을 받아 저장한다")).toBeNull();
    expect(calls.some((c) => c.url.includes("/journeys/"))).toBe(false);
  });

  it("소제목이 없는 기능 설명은 없는 것으로 보고 머리말·한 화면 설명을 그대로 둔다", async () => {
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": { ...ORDERS, explanation: { summary: "", sections: [], generatedAt: "" } } }));
    renderApp("/features/orders");
    expect(await screen.findByText("주문을 받아 저장한다")).toBeInTheDocument();
  });

  it("기능 설명 소제목마다 근거(여정 이름·코드 위치)와 만든 시각을 보이고, 코드가 바뀌었으면 알리고 다시 만들 수 있다", async () => {
    const f: FeatureDetail = {
      ...ORDERS,
      journeys: [{ id: "j1", name: "주문 저장", named: true, file: "fe:src/Order.vue", routes: ["be:POST /orders"] },
        { id: "j2", name: "주문 저장", named: true, file: "fe:src/OrderModal.vue", routes: ["be:POST /orders"] }],
      explanation: { summary: "주문을 받아 저장하는 기능이에요.", generatedAt: "2026-12-20T00:00:00Z",
        sections: [{ q: "언제 막혀요?", text: "재고가 없으면 주문을 막아요.", journeys: ["j1", "j2"], locations: ["fe/src/Order.vue:42", "fe/src/Order.vue:50"] }] },
      explanationStatus: { makeable: true, stale: true },
    };
    const calls = mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": f, "POST /v1/workspaces/ws1/features/orders/explain": { done: 1 } }));
    renderApp("/features/orders");
    await screen.findByText("재고가 없으면 주문을 막아요.");
    const from = within(screen.getByText("근거").parentElement!);
    expect(from.getByText("주문 저장")).toBeInTheDocument();
    expect(from.getByText("Order.vue:42·50")).toHaveAttribute("title", "fe/src/Order.vue:42\nfe/src/Order.vue:50");
    expect(screen.getByText(/만듦$/)).toBeInTheDocument();
    expect(screen.getByText("그 뒤 코드가 바뀌었어요")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "다시 만들기(AI)" }));
    await vi.waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/features/orders/explain"))).toBe(true));
  });

  it("지금 코드와 같은 입력에서 만든 설명이면 다시 만들기 버튼도 낡음 표시도 없다", async () => {
    const f: FeatureDetail = {
      ...ORDERS,
      explanation: { summary: "요약", generatedAt: "2026-12-20T00:00:00Z", sections: [{ q: "무엇을 해요?", text: "주문을 저장해요.", journeys: [], locations: [] }] },
      explanationStatus: { makeable: false, stale: false },
    };
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": f }));
    renderApp("/features/orders");
    await screen.findByText("주문을 저장해요.");
    expect(screen.queryByText("근거")).toBeNull();
    expect(screen.queryByText("그 뒤 코드가 바뀌었어요")).toBeNull();
    expect(screen.queryByRole("button", { name: /다시 만들기/ })).toBeNull();
  });

  it("설명이 없고 만들 수 있으면 한 화면 설명 버튼 대신 기능 설명 만들기 버튼 하나만 둔다", async () => {
    const f: FeatureDetail = {
      ...ORDERS,
      journeys: [{ id: "j1", name: "주문 저장", file: "fe:src/Order.vue", routes: ["be:POST /orders"] }],
      explanationStatus: { makeable: true, stale: false },
    };
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": f, "GET /v1/workspaces/ws1/journeys/j1": { journey: { id: "j1" }, narration: null } }));
    renderApp("/features/orders");
    expect(await screen.findByRole("button", { name: "기능 설명 만들기(AI)" })).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /업무 말로 풀어 보기/ })).toBeNull();
    // 본문 없는 「화면을 따라가면」 소제목을 남기지 않는다(재감사 F-6)
    expect(screen.queryByText(/화면을 따라가면/)).toBeNull();
  });

  it("#code 로 오면(영향 결과의 파일 링크) 접힌 코드 위치를 편다", async () => {
    mockApi(featureApi());
    renderApp("/features/orders#code");
    const code = await screen.findByText("코드 위치");
    const details = code.closest("details");
    expect(details).not.toBeNull();
    await within(details!).findByText("src/routes/orders.ts");
    expect(details!.open).toBe(true);
  });

  it("이걸 바꾸면 영향: 데이터 한 줄, 부르는 화면과 같은 데이터를 바꾸는 기능 — 누르면 그 자리에서 경로가 펼쳐지고, 읽기만 하는 기능은 접힌다", async () => {
    const impact: FeatureImpact = {
      data: [{ table: "주문", source: "be", read: true, write: false, reads: ["주문번호"], writes: [] }],
      screens: [
        { name: "주문 확인", file: "fe:src/OrderCheck.vue", api: "POST /orders/check" },
        { name: "", file: "fe:src/OrderFormInfo.vue", code: "handleOrderBlur", api: "POST /orders/check" },
      ],
      direct: [{ id: "ship", name: "출고", op: "write", table: "주문", columns: ["주문번호"], screen: "출고 등록", api: "POST /shipments" }],
      readers: [{ id: "report", name: "매출 보고", op: "read", table: "주문", columns: [], api: "GET /reports" }],
    };
    const f: FeatureDetail = { ...ORDERS, impact };
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": f }));
    renderApp("/features/orders");
    const section = within(await screen.findByRole("region", { name: "이걸 바꾸면 영향" }));
    expect(section.getByText("주문.주문번호 읽기만 — 다른 기능 데이터는 안 바뀜")).toBeInTheDocument();
    const direct = within(section.getByRole("list", { name: "바로 영향" }));
    expect(direct.getAllByText("POST /orders/check 부름")).toHaveLength(2);
    // 업무 이름이 없는 화면은 파일 이름을 작게 — 함수 이름은 펼친 경로에만
    const unnamed = direct.getByText("OrderFormInfo.vue");
    expect(unnamed).toHaveClass("text-xs");
    expect(direct.getByText("OrderFormInfo.vue › handleOrderBlur")).not.toBeVisible();
    const ship = direct.getByText("주문.주문번호 바꿈").closest("details")!;
    expect(ship.open).toBe(false);
    fireEvent.click(within(ship).getByText("출고"));
    expect(ship.open).toBe(true);
    expect(within(ship).getByText("출고 등록")).toBeInTheDocument();
    expect(within(ship).getByText("POST /shipments")).toBeInTheDocument();
    expect(within(ship).getByRole("link", { name: "기능 페이지: 출고" })).toHaveAttribute("href", "/features/ship");
    // 같은 표를 읽기만 하는 기능은 'N개'로 접힌다
    const readers = section.getByText("같은 표를 읽기만 하는 기능 1개").closest("details")!;
    expect(readers.open).toBe(false);
    expect(within(readers).getByRole("link", { name: "매출 보고" })).toHaveAttribute("href", "/features/report");
    expect(screen.queryByText("어디와 이어져")).toBeNull();
    // 줄 앞 종류 칸(화면·기능)은 낱말 중간에서 끊기지 않는다 (감사 S2 "Featur / e")
    for (const kind of [...direct.getAllByText("화면"), direct.getByText("기능")]) { expect(kind).toHaveClass("whitespace-nowrap", "shrink-0"); }
  });

  it("주의할 규칙: 합친 규칙은 'N곳', 테스트가 있으면 '테스트 있음', 펼치면 검사하는 곳 — '확인 전'은 없다", async () => {
    const f: FeatureDetail = { ...ORDERS, rules: [
      { id: "c1", text: "차단된 주문이면 출고가 막혀요", readable: true, status: "unreviewed", cards: ["c1", "c2"], where: [{ name: "출고 등록", file: "be:src/ship/check.ts", code: "checkBlocked" }, { name: "", file: "be:src/ship/service.ts", code: "ShipService.create" }], tested: true },
      { id: "c3", text: "이미 출고된 주문이면 출고가 막혀요", readable: true, status: "unreviewed", cards: ["c3"], where: [{ name: "", file: "be:src/ship/service.ts", code: "ShipService.create" }], tested: false },
    ] };
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features/orders": f }));
    renderApp("/features/orders");
    const section = within(await screen.findByRole("region", { name: "주의할 규칙" }));
    expect(section.getByText("(검사 2곳)")).toBeInTheDocument();
    expect(section.getAllByText("테스트 있음")).toHaveLength(1);
    expect(section.queryByText("확인 전")).toBeNull();
    const rule = section.getByText("차단된 주문이면 출고가 막혀요").closest("details")!;
    fireEvent.click(within(rule).getByText("차단된 주문이면 출고가 막혀요"));
    // 검사하는 곳: 업무 이름(화면) 먼저, 함수 이름은 옆에 작게 — 업무 이름이 없으면 파일 › 함수
    expect(within(rule).getByText("출고 등록")).toBeInTheDocument();
    expect(within(rule).getByText("checkBlocked")).toHaveClass("text-fg-muted");
    expect(within(rule).getByText("service.ts › ShipService.create")).toBeInTheDocument();
  });
});

describe("화면 여정 이름: 함수 이름(named=false)은 숨긴다 (회귀)", () => {
  const unnamed = { id: "j1", name: "onSubmitOrder", named: false, file: "fe:src/OrderForm.vue", routes: ["be:POST /orders"] };

  it("기능 페이지 '화면을 따라가면' 제목에 함수 이름이 없다 — 업무 이름이 없으면 파일 이름을 작게, '업무 말로' 줄에는 파일 이름도 동사만 붙인 한 줄도 넣지 않는다(oss-r7 S15)", async () => {
    mockApi(featureApi({
      "GET /v1/workspaces/ws1/features/orders": { ...ORDERS, journeys: [unnamed] },
      "GET /v1/workspaces/ws1/journeys/j1": { id: "j1", narration: null },
    }));
    renderApp("/features/orders");
    const how = await screen.findByRole("region", { name: "어떻게 동작해" });
    const head = await within(how).findByRole("heading", { name: "화면을 따라가면 · OrderForm.vue" });
    expect(within(head).getByText("OrderForm.vue")).toHaveClass("text-fg-muted");
    // '업무 말로' 줄은 코드에서 읽은 사람 말이 없으면(파일 이름 + 동사 한 줄뿐) 아예 없다
    expect(within(how).queryByText("업무 말로")).toBeNull();
    expect(within(how).getAllByText("OrderForm.vue")).toHaveLength(1);
    expect(how.textContent).not.toContain("onSubmitOrder");
  });

  it("화면 제목이 있으면 함수 이름 대신 그 제목", async () => {
    mockApi(featureApi({
      "GET /v1/workspaces/ws1/features/orders": { ...ORDERS, journeys: [{ ...unnamed, screen: "주문서" }] },
      "GET /v1/workspaces/ws1/journeys/j1": { id: "j1", narration: null },
    }));
    renderApp("/features/orders");
    const how = await screen.findByRole("region", { name: "어떻게 동작해" });
    expect(await within(how).findByText("화면을 따라가면 · 주문서")).toBeInTheDocument();
    // 화면 이름 같은 사람 말이 있으면 '업무 말로' 줄은 그대로 보인다
    expect(within(how).getByText("업무 말로")).toBeInTheDocument();
    expect(how.textContent).not.toContain("onSubmitOrder");
  });

  it("기능 목록 카드의 한 줄 흐름에도 함수 이름이 없다", async () => {
    mockApi(featureApi({ "GET /v1/workspaces/ws1/features": { features: [{ ...ORDERS, journeys: [{ ...unnamed, name: "주문하기버튼" }] }] } }));
    renderApp("/");
    // 카드의 한 줄 흐름(기능 동사)이 그려질 때까지
    expect((await screen.findAllByText(/주문 저장/)).length).toBeGreaterThan(0);
    // 한글이어도 함수 이름 대신 쓴 이름(named=false)이면 넣지 않는다 — 그 자리는 작은 파일 이름
    expect(document.body.textContent).not.toContain("주문하기버튼");
    expect(screen.getByText("OrderForm.vue")).toHaveClass("text-fg-muted");
  });
});
