import { describe, expect, it } from "vitest";
import type { PackFlowStep } from "../api";
import { focusSteps, place } from "../AnswerFlow";

const st = (id: string, kind: PackFlowStep["kind"], extra: Partial<PackFlowStep> = {}): PackFlowStep => ({ id, kind, label: id, source: "be", ...extra });

describe("focusSteps — 답에 나온 단계만", () => {
  const steps = [
    st("c", "file", { caller: true }),
    st("r", "route", { parent: "c" }),
    st("h", "handler", { parent: "r", ref: "E1" }),
    st("f1", "function", { parent: "h" }),
    st("t1", "table", { parent: "f1" }),
    st("f2", "function", { parent: "f1", ref: "E2" }),
    st("t2", "table", { parent: "f2" }),
    st("f3", "function", { parent: "f2" }),
  ];
  it("머리(화면·라우트)와 keep 단계, 그 아래 표만 남기고 빠진 단계를 건너 부모를 잇는다", () => {
    const out = focusSteps(steps, (s) => s.ref === "E1" || s.ref === "E2");
    expect(out.map((s) => [s.id, s.parent ?? null])).toEqual([["c", null], ["r", "c"], ["h", "r"], ["f2", "h"], ["t2", "f2"]]);
    // 건너뛰고 이은 단계에만 gap
    expect(out.filter((s) => s.gap).map((s) => s.id)).toEqual(["f2"]);
  });
  it("모두 남기면 그대로", () => {
    expect(focusSteps(steps, () => true)).toEqual(steps);
  });
});

describe("place — 저장 층 표를 가로로", () => {
  const steps: PackFlowStep[] = [
    { id: "r", kind: "route", label: "POST /orders", source: "be" },
    { id: "h", kind: "handler", label: "createOrder", source: "be", parent: "r" },
    ...["a", "b", "c", "d", "e"].map((x) => ({ id: x, kind: "table" as const, label: x, source: "be", parent: "h" })),
  ];

  it("wrap 0 이면 부모 열에 세로로 쌓는다", () => {
    const { placed, rows } = place(steps, 0);
    expect(placed.filter((p) => p.lane === "data").map((p) => [p.col, p.row])).toEqual([[0, 0], [0, 1], [0, 2], [0, 3], [0, 4]]);
    expect(rows.data).toBe(5);
  });

  it("wrap n 이면 부모 열부터 n 개씩 가로로, 넘치면 아래 줄로", () => {
    const { placed, rows, cols } = place(steps, 3);
    expect(placed.filter((p) => p.lane === "data").map((p) => [p.col, p.row])).toEqual([[0, 0], [1, 0], [2, 0], [0, 1], [1, 1]]);
    expect(rows.data).toBe(2);
    expect(cols).toBe(3);
  });
});
