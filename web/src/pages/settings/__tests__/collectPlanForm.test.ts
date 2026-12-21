import { describe, expect, it } from "vitest";
import type { PlanWorkspace } from "../collect/collect-plan-api";
import { baseBranchOptions, draftFrom, toPlanInput } from "../collect/collect-plan-form";

const WS: PlanWorkspace = {
  id: "p1", name: "shop", repos: ["/r/a", "/r/b"], repoBases: { "/r/a": "main", "/r/gone": "develop" }, sources: [],
  createdAt: "x", updatedAt: "x", applied: null, run: null,
};

describe("기준 브랜치(repoBases)", () => {
  it("읽은 구성 → 초안 → 저장 본문: 고른 저장소의 값만 남기고 비운 값·뺀 저장소 값은 버린다", () => {
    const draft = draftFrom(WS);
    expect(draft.repoBases).toEqual({ "/r/a": "main", "/r/gone": "develop" });
    expect(toPlanInput(draft).repoBases).toEqual({ "/r/a": "main" });
    expect(toPlanInput({ ...draft, repoBases: { ...draft.repoBases, "/r/b": "release" } }).repoBases).toEqual({ "/r/a": "main", "/r/b": "release" });
    expect(toPlanInput({ ...draft, repoBases: { ...draft.repoBases, "/r/a": "" } }).repoBases).toEqual({});
    expect(toPlanInput({ ...draft, repos: ["/r/b"] }).repoBases).toEqual({});
    expect(draftFrom({ ...WS, repoBases: undefined }).repoBases).toEqual({});
  });

  it("고르기 목록: 기본 브랜치 먼저, origin/ 을 떼고 HEAD·중복은 빼고, 목록에 없는 지금 값은 끝에", () => {
    expect(baseBranchOptions({ branches: ["develop", "origin/develop", "origin/main", "origin/HEAD"], defaultBranch: "main" })).toEqual(["main", "develop"]);
    expect(baseBranchOptions({ branches: ["develop"] }, "release")).toEqual(["develop", "release"]);
    expect(baseBranchOptions(undefined)).toEqual([]);
    // 기본 다음은 develop·main·master·release/*, 나머지는 받은 순서(최근순) 그대로
    expect(baseBranchOptions({ branches: ["feature/a", "develop", "feature/b", "release/1.2", "hotfix/x"], defaultBranch: "main" }))
      .toEqual(["main", "develop", "release/1.2", "feature/a", "feature/b", "hotfix/x"]);
  });
});
