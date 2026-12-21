import { fireEvent, render, screen, within } from "@testing-library/react";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { AnswerSentence, AskAnswer, Owners } from "../api";
import { Problems, problemsLayout, rowLayout, SUMMARY_MIN } from "../Problems";

describe("rowLayout · problemsLayout — 화면 폭이 아니라 목록 자신의 폭으로", () => {
  it("요약이 12rem 남지 않으면 좁은 배치(요약 한 줄 + 보조 줄)", () => {
    expect(SUMMARY_MIN).toBe(192);
    expect(rowLayout(375)).toBe("narrow");
    expect(rowLayout(681)).toBe("narrow");
    expect(rowLayout(682)).toBe("wide");
    expect(rowLayout(761)).toBe("wide");
    expect(rowLayout(762)).toBe("wider");
  });

  it("Witems 셸 안 본문 폭(창 1024·1280·1440 → 약 730·990·1150)과 390 에서 요약 칸이 늘 12rem 이상 — 사람 칸은 옆에 두지 않는다", () => {
    expect(problemsLayout(730)).toBe("wide");
    expect(problemsLayout(990)).toBe("wider");
    expect(problemsLayout(1150)).toBe("wider");
    expect(problemsLayout(375)).toBe("narrow");
    // 목록 폭 = 틀 폭 - 문제 칸 테두리·안쪽 여백(26px)
    for (const w of [700, 707, 708, 787, 788, 1000, 2000]) expect(problemsLayout(w)).toBe(rowLayout(w - 26));
  });
});

const ITEMS: AnswerSentence[] = [
  { section: "decide", text: "포인트도 잔액 표를 따로 둘까?", grade: "code", refs: [1, 2, 3], area: "선수금 잔액" },
  { section: "risk", text: "순수금액 집계 연결은 추정", grade: "inferred", refs: [1], area: "환자 집계" },
];
const OWNERS: Owners = {
  byItem: [[{ identityId: "a", displayName: "최수아" }, { identityId: "b", displayName: "WooJin" }], [{ identityId: "c", displayName: "oksang" }]],
  people: [{ identityId: "a", displayName: "최수아", areas: ["선수금 잔액"], items: 1 }],
};

describe("Problems — 목록 폭을 재어 배치", () => {
  afterEach(() => vi.restoreAllMocks());

  const at = (width: number) => {
    vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width, height: 0, x: 0, y: 0, top: 0, left: 0, right: width, bottom: 0, toJSON: () => ({}) } as DOMRect);
    const { container } = render(<Problems items={ITEMS} owners={OWNERS} lit={null} onPick={() => {}} />);
    return container.firstElementChild as HTMLElement;
  };

  it("좁은 목록(셸 안 좁은 본문)은 요약 한 줄 + 보조 줄, 사람 칸은 아래", () => {
    const root = at(500);
    expect(root.dataset.row).toBe("narrow");
    const row = within(screen.getByRole("region", { name: "확인할 문제" })).getAllByRole("button")[0]!;
    expect(row.className).toContain("grid-cols-[minmax(0,1fr)]");
    expect(row.querySelector("[data-summary]")?.textContent).toBe("포인트도 잔액 표를 따로 둘까?");
    // 보조 줄은 담당자 | 어디(남는 폭) | 근거(줄 끝 칸) — 어디의 기준 폭 때문에 근거만 다음 줄로 떨어지지 않게
    const meta = row.querySelector("[data-where]")!.parentElement!;
    expect(meta.className).toContain("grid-cols-[auto_minmax(0,1fr)_auto]");
    expect(row.querySelector("[data-where]")!.className).not.toMatch(/basis-/);
    expect(meta.lastElementChild).toHaveAttribute("data-grade");
  });

  it("셸 1024 본문(730)은 칸 배치이되 사람 칸은 아래", () => {
    const shell = at(730);
    expect(shell.dataset.row).toBe("wide");
    expect(within(shell).getAllByRole("button")[0]!.className).toContain("grid-cols-[minmax(0,1fr)_minmax(0,13.25rem)_6.5rem_minmax(0,8rem)]");
  });

  it("넓은 본문도 사람 칸은 문제 칸 아래 전체 폭, 건수는 이름 줄 오른쪽 끝(영역과 섞지 않음)", () => {
    const wide = at(990);
    const [problems, people] = within(wide).getAllByRole("region");
    expect(problems).toHaveAccessibleName("확인할 문제");
    expect(people).toHaveAccessibleName("얘기할 사람");
    expect(wide.className).not.toMatch(/grid-cols/);
    const person = within(people!).getAllByRole("button")[0]!;
    expect(person.className).toContain("grid-cols-[8rem_minmax(0,1fr)_auto]");
    expect(person.querySelector("[data-areas]")).toHaveTextContent(/^선수금 잔액$/);
    expect(person.querySelector("[data-count]")?.className).toContain("text-right");
  });

  it("좁으면 건수는 이름 아래", () => {
    at(375);
    const person = within(screen.getByRole("region", { name: "얘기할 사람" })).getAllByRole("button")[0]!;
    expect(person.className).toContain("grid-cols-[6rem_minmax(0,1fr)]");
    expect(person.querySelector("[data-count]")?.className).toContain("row-start-2");
  });

  it("문제는 정할 것 · 확인된 위험 · 추정 위험 묶음으로, 빈 묶음은 소제목도 없다", () => {
    at(990);
    const card = screen.getByRole("region", { name: "확인할 문제" });
    expect(within(card).getAllByRole("heading", { level: 4 }).map((h) => h.textContent)).toEqual(["정할 것 1", "추정 위험 1"]);
    for (const h of within(card).getAllByRole("heading", { level: 4 })) expect(h.className).toContain("text-xs");
    expect(within(within(card).getByRole("list", { name: "추정 위험" })).getByRole("listitem")).toHaveTextContent("순수금액 집계 연결은 추정");
    // 줄에는 종류 칸이 없고(소제목이 말함) 그 폭은 「어디」로, 확인/추정은 정할 것 묶음에서만
    const decide = within(within(card).getByRole("list", { name: "정할 것" })).getByRole("button");
    const risk = within(within(card).getByRole("list", { name: "추정 위험" })).getByRole("button");
    expect(decide.textContent).not.toMatch(/^정할 것/);
    expect(decide.querySelector("[data-grade]")).toHaveTextContent("●확인 · 근거 3");
    expect(risk.textContent).not.toMatch(/^위험/);
    expect(risk.querySelector("[data-grade]")).toHaveTextContent(/^근거 1$/);
    expect(decide.className).toContain("grid-cols-[minmax(0,1fr)_minmax(0,16.25rem)_6.5rem_minmax(0,10rem)]");
  });
});

describe("Problems — 어디는 자르지 않고, 줄을 누르면 그 아래 원문·근거", () => {
  afterEach(() => vi.restoreAllMocks());
  const LONG: AnswerSentence[] = [{ ...ITEMS[0]!, area: "선수금 잔액과 포인트 잔액을 함께 보는 수금 결제 화면의 잔액 요약" }, ITEMS[1]!];
  const ANSWER: AskAnswer = { status: "ok", items: LONG, evidence: [{ n: 1, node: "s1", label: "be/src/services/prepaid/deposit.ts#useDeposit" }], removed: [] };
  const width = (w: number) => vi.spyOn(Element.prototype, "getBoundingClientRect").mockReturnValue({ width: w, height: 0, x: 0, y: 0, top: 0, left: 0, right: w, bottom: 0, toJSON: () => ({}) } as DOMRect);

  it.each([343, 730, 990])("목록 폭 %ipx 에서도 「어디」는 잘리지 않고 줄을 바꾼다", (w) => {
    width(w);
    render(<Problems items={LONG} owners={OWNERS} lit={null} onPick={() => {}} />);
    const where = within(screen.getByRole("region", { name: "확인할 문제" })).getAllByRole("button")[0]!.querySelector("[data-where]")!;
    expect(where).toHaveTextContent("선수금 잔액과 포인트 잔액을 함께 보는 수금 결제 화면의 잔액 요약");
    expect(where.className).toContain("break-words");
    expect(where.className).not.toMatch(/truncate|line-clamp/);
  });

  it("answer 를 주면 고른 줄(lit) 바로 아래에 원문과 근거 전체 경로", () => {
    width(990);
    const onPick = vi.fn();
    const { rerender } = render(<Problems items={LONG} owners={OWNERS} lit={null} onPick={onPick} answer={ANSWER} />);
    const row = within(screen.getByRole("region", { name: "확인할 문제" })).getAllByRole("button")[0]!;
    expect(row).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(row);
    expect(onPick).toHaveBeenCalledWith(expect.objectContaining({ i: 0 }));
    rerender(<Problems items={LONG} owners={OWNERS} lit={0} onPick={onPick} answer={ANSWER} />);
    const li = row.closest("li")!;
    expect(row).toHaveAttribute("aria-expanded", "true");
    expect(li).toHaveTextContent("포인트도 잔액 표를 따로 둘까?[1]useDepositbe/src/services/prepaid/deposit.ts#useDeposit");
  });

  it("접힌 줄은 제목 아래에 무엇이 달라지는지 한 문장, 펼치면 지금·바꾼 뒤·할 일과 코드 줄", () => {
    width(990);
    const items: AnswerSentence[] = [{ section: "risk", headline: "0 이면 저장 거절", text: "수량이 0 인 줄은 날짜만 고쳐도 저장이 거절된다", grade: "inferred", refs: [1], change: { now: "0 도 저장한다", then: "0 이면 오류를 낸다", todo: "화면에서 먼저 알린다" } }];
    const answer: AskAnswer = { ...ANSWER, items, evidence: [{ n: 1, node: "s1", label: "be/src/a.ts#save", line: 12, code: "11\tconst qty = n;\n12\tif (!qty) throw\n13\t" }] };
    const { rerender } = render(<Problems items={items} lit={null} onPick={() => {}} answer={answer} />);
    const li = screen.getByText("0 이면 저장 거절").closest("li")!;
    expect(li).toHaveTextContent("날짜만 고쳐도 저장이 거절된다");
    expect(li).not.toHaveTextContent("바꾼 뒤");
    rerender(<Problems items={items} lit={0} onPick={() => {}} answer={answer} />);
    expect(within(li).getAllByText(/날짜만 고쳐도/)).toHaveLength(1);
    for (const s of ["0 도 저장한다", "0 이면 오류를 낸다", "화면에서 먼저 알린다", "be/src/a.ts#save:12", "if (!qty) throw"]) { expect(li).toHaveTextContent(s); }
    // 근거가 가리킨 줄만 짚는다
    expect([...li.querySelectorAll("[data-line=here]")].map((e) => e.textContent)).toEqual(["12if (!qty) throw"]);
  });

  it("사람 선택을 바깥에서 쥐면(who·onWho) 누른 사람을 알리고, 표시는 받은 값을 따른다", () => {
    width(990);
    const onWho = vi.fn();
    const { rerender } = render(<Problems items={LONG} owners={OWNERS} lit={null} onPick={() => {}} who={null} onWho={onWho} />);
    const person = within(screen.getByRole("list", { name: "얘기할 사람" })).getAllByRole("button")[0]!;
    fireEvent.click(person);
    expect(onWho).toHaveBeenCalledWith("a");
    expect(person).toHaveAttribute("aria-pressed", "false");
    rerender(<Problems items={LONG} owners={OWNERS} lit={null} onPick={() => {}} who="a" onWho={onWho} />);
    expect(person).toHaveAttribute("aria-pressed", "true");
    fireEvent.click(person);
    expect(onWho).toHaveBeenLastCalledWith(null);
  });
});
