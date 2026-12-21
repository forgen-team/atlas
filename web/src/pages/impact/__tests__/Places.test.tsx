import { fireEvent, render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { Feature } from "@/src/pages/features/api";
import type { AnswerSentence, Place, Places } from "../api";
import { groupPlaces, nameTags, PLACE_NAME_MIN, placeName, PlacesList, placesLayout, PLACES_SHOWN } from "../Places";

const place = (path: string, over: Partial<Place> = {}): Place => ({ source: "be", path, layer: "srv", refs: 0, owners: [], ...over });

describe("placesLayout — 화면 폭이 아니라 목록 자신의 폭으로", () => {
  it("이름 칸이 16rem 남지 않으면 좁은 배치(이름 아래 한 줄) — 폭은 칸 바깥 폭, 칸 테두리·안쪽 여백(26px)을 뺀다", () => {
    expect(PLACE_NAME_MIN).toBe(256);
    // 휴대폰(390 → 목록 343), 셸 1024 본문(목록 약 680)은 좁은 배치 — 칸으로 펴면 이름이 낱말 중간에서 꺾인다
    expect(placesLayout(343)).toBe("narrow");
    expect(placesLayout(680)).toBe("narrow");
    expect(placesLayout(759)).toBe("narrow");
    expect(placesLayout(760)).toBe("wide");
    // 셸 1280·1440 본문(목록 약 936·1096)은 칸 배치
    expect(placesLayout(936)).toBe("wide");
    expect(placesLayout(1096)).toBe("wide");
  });
});

describe("groupPlaces — 화면 → 서버 → 데이터 → 다른 저장소, 묶음 안은 서버 순서", () => {
  it("다른 저장소는 층과 상관없이 맨 끝 묶음", () => {
    const g = groupPlaces([
      place("src/b.ts"), place("src/tables.ts", { layer: "data" }), place("app/Revenue.tsx", { layer: "ui", other: true, source: "bi" }),
      place("src/a.vue", { layer: "ui" }), place("src/c.ts"),
    ]);
    expect(g.map((x) => [x.id, x.places.map((p) => p.path)])).toEqual([
      ["ui", ["src/a.vue"]], ["srv", ["src/b.ts", "src/c.ts"]], ["data", ["src/tables.ts"]], ["other", ["app/Revenue.tsx"]],
    ]);
  });
});

describe("placeName — 이미 있는 이름에서만(새로 짓지 않음)", () => {
  const features = [{ id: 1, name: "수금", journeys: [{ name: "수금 결제 화면", named: true, file: "fe:src/pages/Pay.vue" }] }] as unknown as Feature[];
  it("이름 붙은 화면 → 답의 영역 → 없으면 null(화면이 파일 이름을 보인다)", () => {
    expect(placeName(features, place("src/pages/Pay.vue", { source: "fe", layer: "ui", areas: ["결제"] }), (x) => x)).toBe("수금 결제 화면");
    expect(placeName(features, place("src/services/deposit.ts", { areas: [" 선수금 잔액 "] }), (x) => x)).toBe("선수금 잔액");
    expect(placeName([], place("src/util/x.ts"), (x) => x)).toBeNull();
  });
});

describe("nameTags — 묶음 안에서 이름이 겹치는 줄만 파일 이름(확장자 뺌)으로 가른다", () => {
  it("겹치는 이름에만 꼬리표, 겹치지 않는 이름·이름 없는 곳은 없다", () => {
    const a = place("src/pages/PayPage.vue"), b = place("src/apis/desk.ts"), c = place("src/routes/v2/receipts.ts"), d = place("src/util/x.ts"), e = place("src/lib/.env");
    const names = new Map<Place, string | null>([[a, "수금 결제 화면"], [b, "수금 결제 화면"], [c, "선수금 잔액"], [d, null], [e, "수금 결제 화면"]]);
    const tags = nameTags([a, b, c, d, e], (p) => names.get(p) ?? null);
    expect([...tags.entries()].map(([p, t]) => [p.path, t])).toEqual([["src/pages/PayPage.vue", "PayPage"], ["src/apis/desk.ts", "desk"], ["src/lib/.env", ".env"]]);
  });

  it("파일 이름까지 같으면 갈릴 때까지 위 폴더를 붙인다", () => {
    const r = place("src/desk/routes/v2/receipts.ts"), v = place("src/desk/services/v2/receipts.ts"), x = place("src/desk/services/prepaid.ts");
    const tags = nameTags([r, v, x], () => "수금 결제 화면");
    expect([tags.get(r), tags.get(v), tags.get(x)]).toEqual(["routes/v2/receipts", "services/v2/receipts", "prepaid"]);
  });
});

const ITEMS: AnswerSentence[] = [
  { section: "decide", headline: "잔액 표를 따로 둘까?", text: "잔액 표를 따로 둘지 정해야 한다.", grade: "code", refs: [1] },
  { section: "risk", headline: "옛 환불은 빈 사유", text: "옛 환불은 빈 사유다.", grade: "inferred", refs: [2] },
];

describe("PlacesList — 영향받는 곳 전체", () => {
  afterEach(() => vi.restoreAllMocks());

  const srv = Array.from({ length: 8 }, (_, k) => place(`src/services/s${k}.ts`, { tested: k % 2 ? "yes" : "no", refs: k === 0 ? 2 : 0 }));
  srv[6] = { ...srv[6]!, problems: [1], owners: [{ identityId: "b", displayName: "Bob" }] };
  srv[7] = { ...srv[7]!, owners: [{ identityId: "a", displayName: "Alice" }, { identityId: "b", displayName: "Bob" }] };
  const PLACES: Places = {
    list: [
      place("src/apis/pay.ts", { source: "fe", layer: "ui", fix: true, reached: true, refs: 1, problems: [0], tested: "yes", owners: [{ identityId: "a", displayName: "Alice" }] }),
      ...srv,
      place("app/features/revenue/components/summary/ReceiptSummary.tsx", { source: "bi", layer: "ui", other: true, refs: 1, tested: "no" }),
    ],
    folded: 3,
  };

  const at = (width: number, props: { lit?: number | null; who?: string | null } = {}) => {
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width, height: 0, x: 0, y: 0, top: 0, left: 0, right: width, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const names: Record<string, string> = { "src/apis/pay.ts": "수금 결제 화면" };
    const view = render(<PlacesList places={PLACES} items={ITEMS} nameOf={(p) => names[p.path] ?? null} lit={props.lit ?? null} who={props.who ?? null} />);
    return { root: view.container.firstElementChild as HTMLElement, rerender: (lit: number | null, who: string | null) =>
      view.rerender(<PlacesList places={PLACES} items={ITEMS} nameOf={(p) => names[p.path] ?? null} lit={lit} who={who} />) };
  };
  const rows = (group: string) => within(screen.getByRole("list", { name: group })).getAllByRole("listitem");

  it("층별 묶음, 곳마다 고칠 곳/확인만 · 업무 이름(코드 경로는 작게, 자르지 않음) · 문제 · 테스트 · 근거 · 담당자, 접어 둔 수", () => {
    const { root } = at(936);
    expect(root.dataset.row).toBe("wide");
    const list = screen.getByRole("region", { name: "영향받는 곳" });
    expect(within(list).getAllByRole("heading").map((h) => h.textContent)).toEqual(["영향받는 곳10", "화면 1", "서버 8", "다른 저장소 1"]);
    const pay = rows("화면")[0]!;
    expect(pay).toHaveTextContent("고칠 곳수금 결제 화면src/apis/pay.ts문제 1테스트 있음근거 1Alice");
    expect(pay.firstElementChild!.className).toContain("grid-cols-[3.5rem_minmax(0,1fr)_5.5rem_5rem_3.5rem_minmax(0,8rem)]");
    // 이름이 없으면 파일 이름, 다른 저장소는 저장소 이름부터, 분석이 안 닿은 곳은 표시
    const other = rows("다른 저장소")[0]!;
    // 파일 이름으로 대신한 줄은 업무 이름보다 가볍게, 경로 줄은 겹치는 파일 이름 없이 폴더만
    expect(other).toHaveTextContent("확인만ReceiptSummary.tsx호출로 안 닿음bi/app/features/revenue/components/summary/테스트 없음근거 1");
    expect(other.querySelector("[data-fallback]")!.className).toContain("font-mono text-xs text-fg-secondary");
    expect(pay.querySelector("[data-fallback]")).toBeNull();
    expect(other.querySelectorAll("wbr").length).toBeGreaterThan(4);
    expect(other.innerHTML).not.toMatch(/truncate|line-clamp/);
    // 문제 칸의 title 은 걸린 문제 요약
    expect(within(pay).getByText("문제 1")).toHaveAttribute("title", "잔액 표를 따로 둘까?");
    expect(list.querySelector("[data-folded]")).toHaveTextContent("약하게 닿아 접어 둔 곳 3곳은 전체 결과에 있어요.");
    // 전체 결과 주소가 없으면 링크 없이 글만
    expect(within(list).queryByRole("link")).toBeNull();
    // 층 소제목은 칸 제목보다 한 단계 낮게
    expect(within(list).getByRole("heading", { name: "화면 1" }).className).toContain("text-xs font-semibold text-fg-secondary");
  });

  it("말이 같은 파일은 영향받는 곳과 다른 칸에 — 이름·경로만, 처음 몇 개와 「n개 더」, 없으면 칸도 없다", () => {
    const said = Array.from({ length: PLACES_SHOWN + 2 }, (_, k) => ({ source: "be", path: `src/m${k}/mask.ts` }));
    const draw = (extra: Partial<Places>) => <PlacesList places={{ ...PLACES, ...extra }} items={ITEMS} nameOf={(p) => (p.path === "src/m1/mask.ts" ? "연락처 가림" : null)} lit={null} who={null} />;
    const view = render(draw({ said }));
    const card = screen.getByRole("region", { name: "말이 같은 파일" });
    expect(within(screen.getByRole("region", { name: "영향받는 곳" })).queryByText("연락처 가림")).toBeNull();
    const list = () => within(card).getAllByRole("listitem").map((li) => li.textContent);
    expect(list()).toHaveLength(PLACES_SHOWN);
    expect(list().slice(0, 2)).toEqual(["mask.tsbe/src/m0/", "연락처 가림be/src/m1/mask.ts"]);
    fireEvent.click(within(card).getByRole("button", { name: "2개 더" }));
    expect(list()).toHaveLength(PLACES_SHOWN + 2);
    expect(card).not.toHaveTextContent(/확인만|고칠 곳|테스트/);
    view.rerender(draw({}));
    expect(screen.queryByRole("region", { name: "말이 같은 파일" })).toBeNull();
  });

  it("전체 결과 주소를 주면 접어 둔 곳 안내의 「전체 결과」가 링크", () => {
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 936, height: 0, x: 0, y: 0, top: 0, left: 0, right: 936, bottom: 0, toJSON: () => ({}) } as DOMRect);
    render(<MemoryRouter><PlacesList places={PLACES} items={ITEMS} nameOf={() => null} lit={null} who={null} fullHref="/impact/runs/r1?thread=t1" /></MemoryRouter>);
    expect(screen.getByRole("link", { name: "전체 결과" })).toHaveAttribute("href", "/impact/runs/r1?thread=t1");
    expect(screen.getByText(/약하게 닿아 접어 둔 곳 3곳은/).closest("p")).toHaveTextContent("약하게 닿아 접어 둔 곳 3곳은 전체 결과에 있어요.");
  });

  it("같은 묶음에서 업무 이름이 겹치면 그 줄들만 이름 뒤에 파일 이름을 작게", () => {
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: 936, height: 0, x: 0, y: 0, top: 0, left: 0, right: 936, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const list = [place("src/apis/desk.ts", { layer: "ui" }), place("src/queries/desk/mutations.ts", { layer: "ui" }), place("src/pages/Memo.vue", { layer: "ui" }), place("src/routes/desk.ts")];
    const names: Record<string, string> = { "src/apis/desk.ts": "수금 결제 화면", "src/queries/desk/mutations.ts": "수금 결제 화면", "src/pages/Memo.vue": "환자메모", "src/routes/desk.ts": "수금 결제 화면" };
    render(<PlacesList places={{ list, folded: 0 }} items={ITEMS} nameOf={(p) => names[p.path] ?? null} lit={null} who={null} />);
    const tag = (li: HTMLElement) => li.querySelector("[data-tag]")?.textContent ?? null;
    expect(rows("화면").map((li) => tag(li))).toEqual(["desk", "mutations", null]);
    expect(rows("화면")[0]!.querySelector("[data-tag]")!.className).toContain("text-xs");
    // 서버 묶음에는 같은 이름이 하나뿐 — 다른 묶음과는 겹쳐도 가르지 않는다
    expect(rows("서버").map((li) => tag(li))).toEqual([null]);
  });

  it("좁은 목록은 이름 아래 한 줄: 담당자 → 문제 → 테스트 → 근거(꺾여도 잘리지 않음)", () => {
    const { root } = at(680);
    expect(root.dataset.row).toBe("narrow");
    const pay = rows("화면")[0]!;
    expect(pay.firstElementChild!.className).toContain("grid-cols-[3.5rem_minmax(0,1fr)]");
    const meta = pay.firstElementChild!.children[2]!;
    expect(meta.className).toContain("flex-wrap");
    expect(meta.textContent).toBe("Alice문제 1테스트 있음근거 1");
  });

  it("묶음은 처음 몇 개 + 「n개 더」, 펴면 전부 + 「접기」", () => {
    at(936);
    expect(PLACES_SHOWN).toBe(5);
    expect(rows("서버")).toHaveLength(5);
    const more = screen.getByRole("button", { name: "3개 더" });
    expect(more).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(more);
    expect(rows("서버")).toHaveLength(8);
    fireEvent.click(screen.getByRole("button", { name: "접기" }));
    expect(rows("서버")).toHaveLength(5);
    // 다섯 개 이하인 묶음은 버튼이 없다
    expect(within(screen.getByRole("region", { name: "화면" })).queryByRole("button")).toBeNull();
  });

  it("고른 문제가 걸린 곳은 바탕, 고른 사람의 곳은 왼쪽 줄 — 접혀 있어도 보인다", () => {
    const { rerender } = at(936);
    expect(rows("서버").some((li) => li.dataset.place === "be:src/services/s6.ts")).toBe(false);
    rerender(1, null);
    const lit = rows("서버").find((li) => li.dataset.place === "be:src/services/s6.ts")!;
    expect(lit).toHaveAttribute("data-lit");
    expect(lit.firstElementChild!.className).toContain("bg-accent-subtle");
    expect(screen.getByRole("button", { name: "2개 더" })).toBeInTheDocument();
    rerender(null, "b");
    const mine = rows("서버").filter((li) => li.hasAttribute("data-mine")).map((li) => li.dataset.place);
    expect(mine).toEqual(["be:src/services/s6.ts", "be:src/services/s7.ts"]);
    expect(rows("서버").find((li) => li.hasAttribute("data-mine"))!.firstElementChild!.className).toContain("border-accent");
    expect(rows("화면")[0]).not.toHaveAttribute("data-mine");
  });

  it("곳이 없으면 아무것도 그리지 않는다", () => {
    const { container } = render(<PlacesList places={{ list: [], folded: 0 }} items={ITEMS} nameOf={() => null} lit={null} who={null} />);
    expect(container).toBeEmptyDOMElement();
  });

  it("영향받는 곳이 없어도 말이 같은 파일은 보인다", () => {
    render(<PlacesList places={{ list: [], folded: 0, said: [{ source: "be", path: "src/mask.ts" }] }} items={ITEMS} nameOf={() => null} lit={null} who={null} />);
    expect(screen.queryByRole("region", { name: "영향받는 곳" })).toBeNull();
    expect(within(screen.getByRole("region", { name: "말이 같은 파일" })).getAllByRole("listitem")).toHaveLength(1);
  });
});
