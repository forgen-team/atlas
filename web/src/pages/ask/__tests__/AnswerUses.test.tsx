import { describe, expect, it, vi } from "vitest";
import { fireEvent, render, screen, within } from "@testing-library/react";
import type { AnswerClaim, PackFlow, PackFlowStep } from "../api";
import { AnswerOrder, STEPS_WIDE_WIDTH } from "../AnswerHero";
import { AnswerSummary, answerUses, CodePath, entryNames, otherScreens, shownPath, USE_SHOWN, usedCodeNames, UsesTable, type UseGroup } from "../AnswerUses";

const st = (id: string, kind: PackFlowStep["kind"], extra: Partial<PackFlowStep> = {}): PackFlowStep => ({ id, kind, label: id, source: "be", ...extra });
const cites = (...refs: string[]): AnswerClaim => ({ text: "x", grade: "code", conflict: false, evidence: refs.map((ref) => ({ ref, verify: { literals: [], matched: [], missing: [], ok: true } })) });

const FLOW: PackFlow = {
  start: "be:POST /receipts", label: "POST /receipts", more: 0,
  steps: [
    st("s", "screen", { caller: true, ref: "E9", label: "CheckOut.vue", sub: "fe/src/views/desk/CheckOut.vue:12", source: "fe" }),
    st("c", "screen", { parent: "s", caller: true, ref: "E1", label: "desk.ts", sub: "fe/src/apis/desk.ts:10", source: "fe" }),
    st("r", "route", { label: "POST /receipts", ref: "E2" }),
    st("h", "handler", { parent: "r", label: "receiptsV2", ref: "E2" }),
    st("f", "function", { parent: "h", label: "ReceiptsService.create", sub: "src/desk/receipts.ts:49", ref: "E3" }),
    st("t1", "table", { parent: "f", label: "수금", op: "select" }),
    st("t2", "table", { parent: "f", label: "수금", op: "insert" }),
    st("t3", "table", { parent: "f", label: "차트", op: "select" }),
    st("k", "function", { parent: "f", label: "Prepaid.helper", sub: "src/desk/prepaid.ts:3" }),
    st("g", "function", { parent: "f", label: "lockChart", sub: "src/desk/prepaid.ts:134", ref: "E4" }),
    st("t4", "table", { parent: "k", label: "선수금거래", op: "insert" }),
    st("t5", "table", { parent: "k", label: "로그" }),
  ],
};
const NAMES = { E9: "원무 수금 패널", E1: "수금 등록 요청", E2: "수금 등록 API", E4: "차트 잠금" };

describe("answerUses — 쓰는 곳 표의 층", () => {
  it("층별로 전부: 화면(컴포넌트) · 요청 코드(API 호출 파일) · API · 서버(업무 이름 먼저, 그다음 인용, 나머지도 사슬 순서로) · 저장 표 · 읽기만 표 · 표", () => {
    const groups = answerUses(FLOW, [cites("E3")], NAMES);
    expect(groups.map((g) => [g.kind, g.items.map((n) => n.name)])).toEqual([
      ["screen", ["원무 수금 패널"]],
      ["entry", ["수금 등록 요청"]],
      ["api", ["수금 등록 API"]],
      ["server", ["차트 잠금", "create", "helper"]],
      ["writes", ["수금", "선수금거래"]],
      ["reads", ["차트"]],
      ["tables", ["로그"]],
    ]);
  });

  it("업무 이름 먼저, 그 아래 코드 경로(줄 번호 뺌) — 업무 이름이 없으면 파일 이름에서 확장자 뺀 것·메서드 이름", () => {
    const named = answerUses(FLOW, [], NAMES);
    const of = (g: UseGroup[], kind: string) => g.find((x) => x.kind === kind)!.items;
    expect(of(named, "screen")[0]).toEqual({ name: "원무 수금 패널", biz: true, path: "fe/src/views/desk/CheckOut.vue", ref: "E9" });
    expect(of(named, "api")[0]).toEqual({ name: "수금 등록 API", biz: true, code: "POST /receipts", ref: "E2" });
    expect(of(named, "server").find((n) => n.ref === "E4")).toEqual({ name: "차트 잠금", biz: true, code: "lockChart", path: "src/desk/prepaid.ts", ref: "E4" });
    const bare = answerUses(FLOW, [], undefined);
    expect(of(bare, "screen")[0]!.name).toBe("CheckOut");
    expect(of(bare, "entry")[0]!.name).toBe("desk");
    // 업무 이름이 없는 함수는 메서드 이름이 이름 — 클래스까지 든 전체 이름을 아래에 다시 쓰지 않는다
    expect(of(bare, "server")[0]).toEqual({ name: "create", path: "src/desk/receipts.ts", ref: "E3" });
  });

  it("라우트와 같은 근거의 핸들러는 서버 층에 다시 쓰지 않는다, 표는 그 표를 쓰는 가장 가까운 위 단계의 근거", () => {
    const groups = answerUses(FLOW, [], NAMES);
    expect(groups.find((g) => g.kind === "server")!.items.map((n) => n.ref)).not.toContain("E2");
    expect(groups.find((g) => g.kind === "writes")!.items.map((n) => n.ref)).toEqual(["E3", "E3"]);
  });

  it("입력 화면 목록(flow.screens)에 대표 화면(main)이 있으면 화면 층은 그 목록만 — 대표 먼저, 화면마다 여는 곳(entries)", () => {
    const flow: PackFlow = { ...FLOW, screens: [
      { label: "CheckOut.vue", sub: "fe/src/views/desk/CheckOut.vue:12", source: "fe", ref: "E9", main: true, entries: ["fe/src/views/overhaul/Repeat.vue", "fe/src/components/PaymentColumn.vue"] },
      { label: "ReceiptTab.vue", sub: "fe/src/components/patient/ReceiptTab.vue:107", source: "fe", ref: "E13" },
    ] };
    const groups = answerUses(flow, [], { ...NAMES, E13: "환자 정보 수금 탭" });
    const screens = groups.find((g) => g.kind === "screen")!.items;
    expect(screens).toEqual([
      { name: "원무 수금 패널", biz: true, path: "fe/src/views/desk/CheckOut.vue", ref: "E9", entries: ["fe/src/views/overhaul/Repeat.vue", "fe/src/components/PaymentColumn.vue"] },
      { name: "환자 정보 수금 탭", biz: true, path: "fe/src/components/patient/ReceiptTab.vue", ref: "E13" },
    ]);
    // 요청 코드(API 호출 파일)은 그대로 사슬에서
    expect(groups.find((g) => g.kind === "entry")!.items.map((n) => n.name)).toEqual(["수금 등록 요청"]);
    expect(otherScreens(flow, { E13: "환자 정보 수금 탭" })).toEqual([{ name: "환자 정보 수금 탭", biz: true }]);
  });

  it("대표 화면이 없는 옛 목록(다른 화면만)은 사슬의 화면 단계 뒤에 붙인다, 목록이 없으면 사슬의 화면만", () => {
    const flow: PackFlow = { ...FLOW, screens: [{ label: "AfterPayment.vue", sub: "fe/src/views/desk/after/AfterPayment.vue:40", source: "fe" }] };
    const screens = answerUses(flow, [], NAMES).find((g) => g.kind === "screen")!.items;
    expect(screens.map((n) => [n.name, n.path])).toEqual([
      ["원무 수금 패널", "fe/src/views/desk/CheckOut.vue"],
      ["AfterPayment", "fe/src/views/desk/after/AfterPayment.vue"],
    ]);
    expect(otherScreens(flow, NAMES)).toEqual([{ name: "AfterPayment" }]);
    expect(otherScreens(FLOW, NAMES)).toEqual([]);
  });

  it("층 안에서 업무 이름이 있는 항목 먼저 — 대표 화면은 이름이 없어도 맨 앞", () => {
    const flow: PackFlow = { ...FLOW, screens: [
      { label: "CheckOut.vue", sub: "fe/src/views/desk/CheckOut.vue:12", source: "fe", ref: "E30", main: true },
      { label: "Other.vue", sub: "fe/src/Other.vue:1", source: "fe", ref: "E31" },
      { label: "ReceiptTab.vue", sub: "fe/src/ReceiptTab.vue:1", source: "fe", ref: "E13" },
    ] };
    const groups = answerUses(flow, [], { E13: "환자 정보 수금 탭", E4: "차트 잠금" });
    expect(groups.find((g) => g.kind === "screen")!.items.map((n) => n.name)).toEqual(["CheckOut", "환자 정보 수금 탭", "Other"]);
    expect(groups.find((g) => g.kind === "server")!.items[0]!.name).toBe("차트 잠금");
  });

  it("사슬이 비면 층도 없다", () => {
    expect(answerUses({ start: "x", label: "x", more: 0, steps: [] }, [], undefined)).toEqual([]);
  });

  it("쓰는 곳에 이미 보이는 코드 이름(이름·코드·메서드·경로·파일 이름)", () => {
    const known = usedCodeNames(answerUses(FLOW, [], NAMES));
    for (const k of ["lockChart", "CheckOut.vue", "CheckOut", "수금", "POST /receipts"]) { expect(known.has(k)).toBe(true); }
    expect(known.has("postReceipt")).toBe(false);
  });
});

describe("UsesTable — 쓰는 곳 표", () => {
  const groups = answerUses(FLOW, [cites("E3")], NAMES);

  it("층마다 이름표(접지 않음), 업무 이름을 누르면 그 근거를 연다", () => {
    const onOpen = vi.fn();
    render(<UsesTable groups={groups} onOpen={onOpen} />);
    const table = screen.getByRole("region", { name: "쓰는 곳" });
    expect(within(table).getByRole("heading", { name: "쓰는 곳" })).toBeTruthy();
    for (const layer of ["화면", "요청 코드", "API", "서버", "저장 표", "읽기만 표", "표"]) {
      expect(within(table).getByRole("list", { name: layer })).toBeTruthy();
    }
    const screenList = within(table).getByRole("list", { name: "화면" });
    expect(screenList).toHaveTextContent("원무 수금 패널");
    expect(screenList).toHaveTextContent("fe/src/views/desk/CheckOut.vue");
    fireEvent.click(within(screenList).getByRole("button", { name: "원무 수금 패널" }));
    expect(onOpen).toHaveBeenCalledWith("E9");
    fireEvent.click(screen.getByRole("button", { name: "선수금거래" }));
    expect(onOpen).toHaveBeenLastCalledWith("E3");
  });

  it("화면마다 여는 곳(entries)은 파일 이름(확장자 뺌)만 「·」로 한 덩어리 — 전체 경로는 title", () => {
    const entries = ["fe/src/views/overhaul/Repeat.vue", "fe/src/components/PaymentColumn.vue", "fe/src/other/Repeat.vue"];
    render(<UsesTable groups={[{ kind: "screen", items: [{ name: "데스크 수금 화면", path: "fe/a/CheckOut.vue", ref: "E9", entries }] }]} onOpen={() => {}} />);
    const item = within(screen.getByRole("list", { name: "화면" })).getByRole("listitem");
    expect(item).toHaveTextContent("여는 곳 Repeat · PaymentColumn");
    expect(item).not.toHaveTextContent("fe/src/views/overhaul");
    expect(within(item).getByText(/^여는 곳/).getAttribute("title")).toBe(entries.join("\n"));
  });

  it("업무 이름이 없는 항목은 코드 이름을 font-mono 작은 글자로 — 업무 이름(글자)과 모양으로 구별", () => {
    render(<UsesTable groups={[{ kind: "server", items: [{ name: "차트 잠금", biz: true, ref: "E4" }, { name: "createReceipts", ref: "E3" }] }]} onOpen={() => {}} />);
    const nameOf = (n: string) => screen.getByRole("button", { name: n }).querySelector("[data-use-name]")!;
    expect(nameOf("차트 잠금").className).not.toContain("font-mono");
    expect(nameOf("createReceipts").className).toContain("font-mono");
  });

  it("층 이름(dt)은 칸 안 소제목(text-xs font-semibold text-fg-secondary, 아래 선 없음), 코드 이름 버튼은 보조색", () => {
    render(<UsesTable groups={[{ kind: "server", items: [{ name: "차트 잠금", biz: true, ref: "E4" }, { name: "createReceipts", ref: "E3" }] }]} onOpen={() => {}} />);
    const dt = document.querySelector("dt")!;
    expect(dt.className).toContain("text-xs font-semibold text-fg-secondary");
    expect(dt.className).not.toContain("border-b");
    const nameOf = (n: string) => screen.getByRole("button", { name: n }).querySelector("[data-use-name]")!;
    expect(nameOf("createReceipts").className).toContain("text-fg-secondary");
    expect(nameOf("차트 잠금").className).toContain("text-fg");
    expect(nameOf("차트 잠금").className).not.toContain("text-fg-secondary");
  });

  it("좁은 폭(층 이름이 위)에서는 층 이름이 묶음 소제목처럼 아래 옅은 선 — 넓은 폭 왼쪽 열은 선 없음", () => {
    const groups: UseGroup[] = [{ kind: "api", items: [{ name: "수금 등록 API", ref: "E2" }] }];
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 320, height: 0, x: 0, y: 0, top: 0, left: 0, right: 320, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const narrow = render(<UsesTable groups={groups} onOpen={() => {}} />);
    expect(narrow.container.querySelector("dl")!.className).toContain("[&>dt]:border-b");
    narrow.unmount();
    spy.mockReturnValue({ width: 900, height: 0, x: 0, y: 0, top: 0, left: 0, right: 900, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const wide = render(<UsesTable groups={groups} onOpen={() => {}} />);
    expect(wide.container.querySelector("dl")!.className).not.toContain("border-b");
    spy.mockRestore();
  });

  it("shownPath: 파일 이름으로 대신한 항목은 폴더까지만(루트 파일이면 없음), 업무 이름·함수 항목은 경로 그대로", () => {
    expect(shownPath({ name: "desk", path: "apps/erp/src/apis/desk.ts" })).toBe("apps/erp/src/apis/");
    expect(shownPath({ name: "desk", path: "desk.ts" })).toBeUndefined();
    expect(shownPath({ name: "수금 요청", biz: true, path: "apps/erp/src/apis/desk.ts" })).toBe("apps/erp/src/apis/desk.ts");
    expect(shownPath({ name: "createReceipts", path: "src/desk/services/v2/receipts.ts" })).toBe("src/desk/services/v2/receipts.ts");
    expect(shownPath({ name: "x" })).toBeUndefined();
  });

  it("entryNames: 경로에서 파일 이름만, 확장자 빼고, 같은 이름은 한 번", () => {
    expect(entryNames(["a/b/X.vue", "c/Y.ts", "d/X.vue"])).toBe("X · Y");
  });

  it("쓰는 곳은 리포트 칸 — 칸 머리에 제목만(h3) 두고 표는 그 아래", () => {
    render(<UsesTable groups={[{ kind: "api", items: [{ name: "수금 등록 API", ref: "E2" }] }]} onOpen={() => {}} />);
    const card = screen.getByRole("region", { name: "쓰는 곳" });
    const head = within(card).getByRole("heading", { level: 3 });
    expect(head).toHaveTextContent(/^쓰는 곳$/);
    expect(head.closest("header")).not.toBeNull();
    expect(card.className).toContain("border");
  });

  it("한 층이 넘치면 처음 몇 개 + 「n개 더」 — 누르면 다 보이고 「접기」", () => {
    const n = USE_SHOWN.server + 2;
    const many: UseGroup[] = [{ kind: "server", items: Array.from({ length: n }, (_, i) => ({ name: `fn${i}`, ref: "E1" })) }];
    render(<UsesTable groups={many} onOpen={() => {}} />);
    expect(screen.queryByRole("button", { name: `fn${n - 1}` })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "2개 더" }));
    expect(screen.getByRole("button", { name: `fn${n - 1}` })).toBeTruthy();
    expect(screen.getByRole("button", { name: "접기" })).toHaveAttribute("aria-expanded", "true");
    // 「접기」를 누르면 처음 몇 개로 돌아온다
    fireEvent.click(screen.getByRole("button", { name: "접기" }));
    expect(screen.queryByRole("button", { name: `fn${n - 1}` })).toBeNull();
    expect(screen.getByRole("button", { name: "2개 더" })).toHaveAttribute("aria-expanded", "false");
  });

  it("폰 폭(칸이 좁아 층 이름이 위)에서만 이름 버튼·「n개 더」에 누르는 높이(min-h-touch)", () => {
    const n = USE_SHOWN.server + 1;
    const many: UseGroup[] = [{ kind: "server", items: Array.from({ length: n }, (_, i) => ({ name: `fn${i}`, ref: "E1" })) }];
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 320, height: 0, x: 0, y: 0, top: 0, left: 0, right: 320, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const narrow = render(<UsesTable groups={many} onOpen={() => {}} />);
    expect(within(narrow.container).getByRole("button", { name: "fn0" }).className).toContain("min-h-touch");
    expect(within(narrow.container).getByRole("button", { name: "1개 더" }).className).toContain("min-h-touch");
    narrow.unmount();
    spy.mockReturnValue({ width: 700, height: 0, x: 0, y: 0, top: 0, left: 0, right: 700, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const wide = render(<UsesTable groups={many} onOpen={() => {}} />);
    expect(within(wide.container).getByRole("button", { name: "fn0" }).className).not.toContain("min-h-touch");
    expect(within(wide.container).getByRole("button", { name: "1개 더" }).className).not.toContain("min-h-touch");
    spy.mockRestore();
  });

  it("이름 + 경로가 한 덩어리 버튼 — 폰 폭 누르는 높이는 덩어리에, 근거 없는 항목도 같은 줄 리듬(감사 N-05)", () => {
    const g: UseGroup[] = [{ kind: "server", items: [{ name: "수금 저장", biz: true, ref: "E1", code: "createReceipts", path: "src/desk/receipt.ts" }, { name: "근거 없음", biz: true, path: "src/desk/other.ts" }] }];
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 320, height: 0, x: 0, y: 0, top: 0, left: 0, right: 320, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const { container } = render(<UsesTable groups={g} onOpen={() => {}} />);
    const btn = within(container).getByRole("button", { name: "수금 저장" });
    expect(btn.className).toContain("min-h-touch");
    expect(btn).toHaveTextContent("src/desk/receipt.ts");
    expect(btn.querySelector("[data-use-name]")!.className).not.toContain("min-h-touch");
    const bare = within(container).getByText("근거 없음").parentElement!;
    expect(bare.tagName).toBe("DIV");
    expect(bare.className).toContain("min-h-touch");
    expect(bare).toHaveTextContent("src/desk/other.ts");
    spy.mockRestore();
  });

  it("칸 폭이 좁으면(창 폭이 아니라 칸 실제 폭) 층 이름이 위로 쌓인다", () => {
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 320, height: 0, x: 0, y: 0, top: 0, left: 0, right: 320, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const { container, unmount } = render(<UsesTable groups={groups} onOpen={() => {}} />);
    expect(container.querySelector("dl")!.dataset.layout).toBe("stack");
    unmount();
    spy.mockReturnValue({ width: 700, height: 0, x: 0, y: 0, top: 0, left: 0, right: 700, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const wide = render(<UsesTable groups={groups} onOpen={() => {}} />);
    expect(wide.container.querySelector("dl")!.dataset.layout).toBe("side");
    spy.mockRestore();
  });

  it("층이 없으면 아무것도 그리지 않는다", () => {
    const { container } = render(<UsesTable groups={[]} onOpen={() => {}} />);
    expect(container.innerHTML).toBe("");
  });
});

describe("CodePath — 코드 경로는 자르지 않고 / 뒤에서 꺾는다", () => {
  it("글자는 그대로, 꺾을 자리(<wbr>)는 / 와 . 뒤에만", () => {
    const { container } = render(<CodePath text="apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue" />);
    const code = container.querySelector("code")!;
    expect(code.textContent).toBe("apps/erp/src/views/desk/visit/ShopOrderPaymentCheckOut.vue");
    expect(code.className).not.toMatch(/truncate|break-all/);
    expect(code.querySelectorAll("wbr")).toHaveLength(7);
    for (const w of code.querySelectorAll("wbr")) { expect(w.previousSibling?.textContent).toMatch(/[/.]$/); }
  });
});

describe("AnswerSummary — 결론 한 문장", () => {
  it("결론이 있으면 문장, 없거나 비면(옛 답) 아무것도 그리지 않는다", () => {
    render(<AnswerSummary conclusion={{ text: "수금을 저장합니다.", claims: [1] }} />);
    expect(screen.getByText("수금을 저장합니다.")).toBeTruthy();
    expect(render(<AnswerSummary conclusion={undefined} />).container.innerHTML).toBe("");
    expect(render(<AnswerSummary conclusion={{ text: "  ", claims: [] }} />).container.innerHTML).toBe("");
  });

  it("이미 저장된 긴 결론(두 문장·170자)도 줄바꿈해 전부 보인다 — 자르지 않고 툴팁에만 두지 않는다", () => {
    const long = "수금 화면에서 수금 완료를 누르면 서버가 기록한다. ".repeat(5).trim();
    const { container } = render(<AnswerSummary conclusion={{ text: long, claims: [1] }} />);
    const p = container.querySelector("p")!;
    expect(p.textContent).toBe(long);
    expect(p.className).not.toMatch(/line-clamp|truncate/);
    expect(p.getAttribute("title")).toBeNull();
  });
});

describe("AnswerOrder — 동작 단계 배치", () => {
  it("창 폭이 아니라 칸 실제 폭으로: 좁으면 층과 코드 이름이 무슨 일 아래로", () => {
    const items = [{ label: "요청 보냄", layer: "api", key: "postReceiptV2", claims: [] }];
    const spy = vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: STEPS_WIDE_WIDTH - 1, height: 0, x: 0, y: 0, top: 0, left: 0, right: STEPS_WIDE_WIDTH - 1, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const narrow = render(<AnswerOrder items={items} chartOpen={false} renderClaims={() => null} />);
    expect(narrow.container.querySelector("ol")!.dataset.layout).toBe("narrow");
    narrow.unmount();
    spy.mockReturnValue({ width: STEPS_WIDE_WIDTH, height: 0, x: 0, y: 0, top: 0, left: 0, right: STEPS_WIDE_WIDTH, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const wide = render(<AnswerOrder items={items} chartOpen={false} renderClaims={() => null} />);
    expect(wide.container.querySelector("ol")!.dataset.layout).toBe("wide");
    spy.mockRestore();
  });
});
