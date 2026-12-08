import { describe, expect, it } from "vitest";
import { ApiError, describeError, errorFromBody, errorFromText } from "../client";

describe("errorFromBody", () => {
  it("reads {error: {code, message}}", () => {
    const e = errorFromBody(409, { error: { code: "PAUSED", message: "the workspace is paused" } });
    expect([e.status, e.code, e.message]).toEqual([409, "PAUSED", "the workspace is paused"]);
  });
  it("still reads the old {error: string}", () => {
    expect(errorFromBody(400, { error: "bad" }).code).toBe("HTTP_ERROR");
  });
  it("reads a JSON error from a text body, and keeps plain text", () => {
    expect(errorFromText(404, '{"error":{"code":"NOT_FOUND","message":"no run"}}').code).toBe("NOT_FOUND");
    expect(errorFromText(500, "boom").message).toBe("boom");
  });
});

describe("error params (QA-06 · QA-07)", () => {
  it("reads error.params and puts them in the screen sentence, not the English message", () => {
    const body = { error: { code: "NOT_GIT_REPO", message: "the folder is missing or is not a git repository: /x/y", params: { path: "/x/y" } } };
    const e = errorFromBody(400, body);
    expect(e.params).toEqual({ path: "/x/y" });
    expect(describeError(e)).toBe("이 폴더를 찾을 수 없거나 git 저장소가 아니에요: /x/y");
    expect(describeError(errorFromBody(400, { error: { code: "ENV_VAR_EMPTY", message: "environment variable X is empty or not set", params: { name: "X" } } })))
      .toBe("환경변수 X 가 비어 있어요. 값을 넣은 뒤 atlas 를 다시 시작하세요.");
  });
  it("says AI is off in words for LLM_DISABLED, whatever the status", () => {
    expect(describeError(new ApiError(409, "LLM_DISABLED", "llm: disabled (provider none)"))).toBe("AI 가 꺼져 있어요. 설정 > AI 에서 먼저 켜세요.");
  });
});

describe("describeError", () => {
  it("네트워크 실패는 브라우저 원문(Failed to fetch) 대신 사람 말로 말한다", () => {
    const text = describeError(new TypeError("Failed to fetch"));
    expect(text).not.toContain("Failed to fetch");
    expect(text).toBe("atlas 에 연결하지 못했어요. 실행 중인지 확인한 뒤 다시 시도해 주세요.");
  });
  it("shows the Korean line for a code whose message is now English", () => {
    expect(describeError(new ApiError(409, "PAUSED", "the workspace is paused"))).toBe("일시 중지된 작업 공간이에요. 다시 켠 뒤 모으세요.");
    expect(describeError(new ApiError(400, "LLM_REQUIRED", "set an LLM provider"))).toBe("설정에서 공급자와 외부 전송 동의가 필요합니다");
  });
  it("keeps the status rules for other codes", () => {
    expect(describeError(new ApiError(403, "OWNER_ONLY", "only the owner"))).toBe("회사 지식은 소유자 계정에서만 쓸 수 있어요.");
    expect(describeError(new ApiError(400, "BAD_INPUT", "diff 입력에는 source·base·head 가 필요해요"))).toBe("diff 입력에는 source·base·head 가 필요해요");
    expect(describeError(new ApiError(500, "INTERNAL", "internal error"))).toBe("서버 오류가 났어요. 잠시 후 다시 시도해 주세요.");
  });
});
