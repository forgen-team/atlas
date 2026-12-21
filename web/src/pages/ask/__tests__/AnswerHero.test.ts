import { describe, expect, it } from "vitest";
import type { AnswerClaim, Hero, HeroItem, PackFlow, PackFlowStep } from "../api";
import { checkGroups, fieldRows, heroBlocks, heroCount, railPath, railSteps, splitChecks } from "../AnswerHero";

const st = (id: string, kind: PackFlowStep["kind"], extra: Partial<PackFlowStep> = {}): PackFlowStep => ({ id, kind, label: id, source: "be", ...extra });
const cites = (...refs: string[]): AnswerClaim => ({ text: "x", grade: "code", conflict: false, evidence: refs.map((ref) => ({ ref, verify: { literals: [], matched: [], missing: [], ok: true } })) });

const FLOW: PackFlow = {
  start: "be:POST /receipts", label: "POST /receipts", more: 0,
  steps: [
    st("c", "file", { caller: true, ref: "E1", label: "desk.ts", sub: "fe/src/api/desk.ts:10", source: "fe" }),
    st("r", "route", { parent: "c", label: "POST /receipts", ref: "E2" }),
    st("h", "handler", { parent: "r", label: "ReceiptsService.create", ref: "E3" }),
    st("f", "function", { parent: "h", label: "helper" }),
    st("t1", "table", { parent: "h", label: "수금", op: "insert" }),
    st("t2", "table", { parent: "h", label: "차트", op: "select" }),
    st("t3", "table", { parent: "f", label: "수금", op: "select" }),
    st("t4", "table", { parent: "f", label: "선수금" }),
  ],
};

describe("railPath · railSteps — AI 동작 단계가 없을 때의 동작 순서", () => {
  it("화면·API 머리와 답이 인용했거나 업무 이름이 붙은 단계만, 업무 이름을 먼저(코드 경로는 쓰는 곳 표가 말한다)", () => {
    const out = railPath(FLOW, [cites("E3")], { E1: "수금 화면" });
    expect(out.map((s) => [s.title, s.layer])).toEqual([
      ["수금 화면", "screen"],
      ["POST /receipts", "api"],
      ["ReceiptsService.create", "process"],
    ]);
  });

  it("행마다 그 단계를 인용한 답 문장 번호(앞 셋) — 인용한 문장이 없으면 빈 목록(펴지 않는 행)", () => {
    const out = railSteps(FLOW, [cites("E3"), cites("E2", "E3")], { E1: "수금 화면" });
    expect(out.map((s) => [s.label, s.claims])).toEqual([["수금 화면", []], ["POST /receipts", [2]], ["ReceiptsService.create", [1, 2]]]);
  });
});

describe("heroBlocks — 주인공과 다른 면", () => {
  const block = (kind: Hero["kind"], n: number, auto = 0): Hero => ({
    kind, items: [...Array.from({ length: n }, (_, i) => ({ label: `v${i}`, claims: [1] })), ...Array.from({ length: auto }, (_, i) => ({ label: `a${i}`, auto: true, claims: [1] }))],
  });
  it("주인공 먼저, 빈 블록과 같은 종류는 빼고, 입력 값 수는 자동으로 붙는 값을 세지 않는다", () => {
    const out = heroBlocks(block("fields", 3, 2), [block("checks", 0), block("steps", 2), block("fields", 1)]);
    expect(out.map((b) => b.kind)).toEqual(["fields", "steps"]);
    expect(heroCount(out[0]!)).toBe(3);
    expect(heroBlocks(null, null)).toEqual([]);
  });
});

describe("fieldRows", () => {
  it("하위 값은 바로 위 상위 값 아래로 묶고, 상위 없이 시작한 하위 값은 그대로 한 행이 된다", () => {
    const f = (label: string, sub = false) => ({ label, sub, claims: [1] });
    const rows = fieldRows([f("a", true), f("b"), f("b1", true), f("b2", true), f("c")]);
    expect(rows.map((r) => [r.it.label, r.children.map((c) => c.it.label)])).toEqual([["a", []], ["b", ["b1", "b2"]], ["c", []]]);
  });
});

describe("막힘 묶음 단 나누기(splitChecks)", () => {
  const mk = (group: string, n: number, from = 0) => Array.from({ length: n }, (_, k) => ({ label: `${group}${from + k}`, group, claims: [] }) as HeroItem);
  const names = (cols: ReturnType<typeof splitChecks>) => cols.map((c) => c.map((p) => `${p.name}${p.cont ? "+" : ""}:${p.items.length}`));

  it("묶음은 통째로 담고, 단마다 행 수가 비슷하게", () => {
    const groups = checkGroups([...mk("화면", 1), ...mk("권한", 1), ...mk("요청", 4), ...mk("금액", 6)]);
    const cols = splitChecks(groups, 3);
    // 금액(6)은 몫보다 커서 끊을 수 있지만, 끊어도 행 하나 넘게 낮아지지 않으면 통째로 둔다
    expect(names(cols)).toEqual([["화면:1", "권한:1"], ["요청:4"], ["금액:6"]]);
  });

  it("너무 큰 묶음만 끊고, 이어지는 단에 머리를 다시 쓴다(cont)", () => {
    const groups = checkGroups([...mk("요청", 2), ...mk("금액", 10)]);
    const cols = splitChecks(groups, 2);
    expect(cols).toHaveLength(2);
    expect(cols[1]![0]).toMatchObject({ name: "금액", cont: true });
    expect(cols.flat().reduce((s, p) => s + p.items.length, 0)).toBe(12);
  });

  it("한 단이면 그대로, 작은 묶음은 끊지 않는다", () => {
    const groups = checkGroups([...mk("a", 3), ...mk("b", 3)]);
    expect(names(splitChecks(groups, 1))).toEqual([["a:3", "b:3"]]);
    expect(names(splitChecks(groups, 2))).toEqual([["a:3"], ["b:3"]]);
  });
});
