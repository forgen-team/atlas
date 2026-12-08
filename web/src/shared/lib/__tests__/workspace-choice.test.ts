import { describe, expect, it } from "vitest";
import { initialChoice } from "../workspace";

describe("initialChoice", () => {
  it("picks the workspace atlas init opened and remembers it", () => {
    expect(initialChoice("?ws=01ABC")).toBe("01ABC");
    expect(initialChoice("")).toBe("01ABC");
  });

  it("falls back to the remembered one", () => {
    localStorage.setItem("atlas.workspace", "01XYZ");
    expect(initialChoice("?other=1")).toBe("01XYZ");
  });
});
