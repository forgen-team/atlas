import { describe, expect, it } from "vitest";
import { hasIcon } from "../icons";

// 화면 소스의 페이지 동작 아이콘 이름(`icon: "…"`)
const sources = import.meta.glob(["../../../**/*.{ts,tsx}", "!../../../**/__tests__/**"], { query: "?raw", import: "default", eager: true }) as Record<string, string>;

describe("page action icons", () => {
  it("every icon name a screen uses has a picture (an unknown name is drawn as ⋯ next to the real ⋯)", () => {
    const used = Object.entries(sources).flatMap(([file, text]) => [...text.matchAll(/\bicon: "([a-z0-9-]+)"/g)].map((m) => `${file}: ${m[1]}`));
    expect(used.length).toBeGreaterThan(3);
    expect(used.filter((u) => !hasIcon(u.split(": ")[1]!))).toEqual([]);
  });
});
