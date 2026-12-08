import { render, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { FocusIn } from "../FocusIn";

describe("FocusIn (QA-16)", () => {
  it("moves the focus from outside the sheet to its first field", async () => {
    render(
      <div>
        <button>페이지 단추</button>
        <div role="dialog" aria-label="시트" tabIndex={-1}>
          <button>닫기</button>
          <FocusIn><form><input aria-label="이름" /><button type="submit">추가</button></form></FocusIn>
        </div>
      </div>,
    );
    screen.getByRole("button", { name: "페이지 단추" }).focus();
    await waitFor(() => expect(screen.getByRole("textbox", { name: "이름" })).toHaveFocus());
  });

  it("leaves a focus that is already inside alone (autoFocus)", async () => {
    render(
      <div role="dialog" aria-label="시트" tabIndex={-1}>
        <FocusIn><input aria-label="처음" /><input aria-label="이미 포커스" autoFocus /></FocusIn>
      </div>,
    );
    await new Promise((resolve) => setTimeout(resolve, 20));
    expect(screen.getByRole("textbox", { name: "이미 포커스" })).toHaveFocus();
  });

  it("falls back to the sheet itself when there is nothing to type in", async () => {
    render(<div role="dialog" aria-label="시트" tabIndex={-1}><FocusIn><p>안내만 있어요</p></FocusIn></div>);
    await waitFor(() => expect(screen.getByRole("dialog", { name: "시트" })).toHaveFocus());
  });
});
