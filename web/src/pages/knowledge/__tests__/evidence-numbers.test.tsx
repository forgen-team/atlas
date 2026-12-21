import { render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import type { Evidence, Verification } from "@/src/shared/api/knowledge";
import { EvidenceView, otherNumbers } from "../EvidenceView";

// 근거 원문은 줄마다 `줄번호: 코드` 꼴(묻기·기능 화면 근거가 같이 쓰는 부품)
const EV: Evidence = {
  id: "e9", kind: "code_span", state: "live",
  quote: "83: const a = 30;\n86: const b = 7;\n1107: }",
  locator: { repo: "fe", path: "src/Pay.vue", startLine: 83, endLine: 1107, commit: "abcdef1" },
};
const VERIFY: Verification = { literals: [], matched: [], missing: [], otherNumbers: ["83", "86", "1107", "30", "7"], ok: false };

describe("근거 대조의 다른 숫자", () => {
  it("줄 머리의 줄 번호와 줄 범위의 숫자는 빼고 코드 값만 남긴다", () => {
    expect(otherNumbers(VERIFY, EV)).toEqual(["30", "7"]);
  });

  it("줄 범위 시작·끝 숫자는 원문에 줄 머리가 없어도 뺀다", () => {
    const ev: Evidence = { ...EV, quote: "const a = 30;", locator: { ...EV.locator, startLine: 12, endLine: 40 } };
    expect(otherNumbers({ ...VERIFY, otherNumbers: ["12", "40", "30"] }, ev)).toEqual(["30"]);
  });

  it("서랍 화면: 노란 다른 숫자 칸에 줄 번호가 나오지 않는다", () => {
    render(<ul><EvidenceView item={{ evidence: EV, verify: VERIFY }} index={8} /></ul>);
    const warn = screen.getByText(/30, 7/);
    expect(warn.textContent).not.toMatch(/83|86|1107/);
  });

  it("줄 번호만 있던 대조면 다른 숫자 칸이 없다", () => {
    render(<ul><EvidenceView item={{ evidence: EV, verify: { ...VERIFY, otherNumbers: ["83", "1107"] } }} index={8} /></ul>);
    expect(screen.queryByText(/다른 숫자/)).toBeNull();
    expect(screen.getByText("대조할 숫자·식별자가 없는 해석이에요.")).toBeInTheDocument();
  });
});
