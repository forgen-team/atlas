import { describe, expect, it } from "vitest";
import { plainRuleTitle } from "../knowledge-labels";

describe("plainRuleTitle — 규칙 제목 앞 코드 이름 빼기", () => {
  it("사람이 읽는 문구가 있으면 앞 코드 이름을 뺀다", () => {
    expect(plainRuleTitle("receipt.detail 수정: 「삭제된 수금상세는 수정할 수 없습니다.」 안내")).toBe("수정: 「삭제된 수금상세는 수정할 수 없습니다.」 안내");
    expect(plainRuleTitle("patient 삭제 거절 — 이미 청구된 수리가 있는 환자는 삭제할 수 없습니다")).toBe("삭제 거절 — 이미 청구된 수리가 있는 환자는 삭제할 수 없습니다");
  });
  it("문구가 없거나 한글로 시작하면 그대로 둔다", () => {
    expect(plainRuleTitle("user 삭제: MAX_COUNT = 3")).toBe("user 삭제: MAX_COUNT = 3");
    expect(plainRuleTitle("수금 거절 — 잔액 부족")).toBe("수금 거절 — 잔액 부족");
    expect(plainRuleTitle("login")).toBe("login");
  });
});
