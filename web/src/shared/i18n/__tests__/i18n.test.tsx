import { describe, expect, it } from "vitest";
import { render, screen } from "@testing-library/react";
import { ApiError, describeError } from "@/src/shared/api/client";
import { getLang, setLang, syncDocumentLang, t, useT } from "@/src/shared/i18n";
import { fill, toLang } from "../core";

function Hello() {
  const tt = useT();
  return <p>{tt("common.error.failed_with", { message: "boom" })}</p>;
}

describe("screen language", () => {
  it("reads a server or browser value as en or ko", () => {
    expect(toLang("ko-KR")).toBe("ko");
    expect(toLang("en_US.UTF-8")).toBe("en");
    expect(toLang("")).toBeNull();
  });

  it("keeps <html lang> on the screen language once the standalone page syncs it", () => {
    setLang("ko");
    const stop = syncDocumentLang();
    expect(document.documentElement.lang).toBe("ko");
    setLang("en");
    expect(document.documentElement.lang).toBe("en");
    stop();
    setLang("ko");
    expect(document.documentElement.lang).toBe("en");
  });

  it("fills placeholders and keeps unknown ones", () => {
    expect(fill("{a} and {b}", { a: 1 })).toBe("1 and {b}");
  });

  it("switches t and useT, and remembers the choice", () => {
    setLang("en");
    expect(getLang()).toBe("en");
    expect(t("common.error.failed")).toBe("The request failed.");
    expect(localStorage.getItem("atlas.lang")).toBe("en");
    const { rerender } = render(<Hello />);
    expect(screen.getByText("The request failed: boom")).toBeInTheDocument();
    setLang("ko");
    rerender(<Hello />);
    expect(screen.getByText("요청에 실패했어요: boom")).toBeInTheDocument();
  });

  it("describes API errors in the screen language", () => {
    const busy = new ApiError(409, "COLLECT_BUSY", "busy");
    setLang("en");
    expect(describeError(busy)).toBe("This workspace is already collecting");
    expect(describeError(new ApiError(404, "NOT_FOUND", "x"))).toBe("The requested item was not found.");
    setLang("ko");
    expect(describeError(busy)).toBe("이 작업 공간은 이미 모으는 중이에요");
  });
});
