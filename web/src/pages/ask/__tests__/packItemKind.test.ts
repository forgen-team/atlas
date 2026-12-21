import { describe, expect, it } from "vitest";
import type { PackItem } from "../api";
import { packItemKind } from "../TurnView";
import { evidenceKindLabel } from "@/src/shared/lib/knowledge-labels";

const item = (kind: string, derivedFrom?: string): PackItem => ({
  ref: "E1", source: "code", score: 0, matched: null, label: "x",
  evidence: { id: "", kind, locator: {} as PackItem["evidence"]["locator"], quote: "q", state: "live", derivedFrom },
});
const t = (key: string) => `<${key}>`;

describe("packItemKind — 근거 항목 종류 표시", () => {
  it("서버의 코드 검색 결과는 「코드 검색 결과」 하나로 (이력 통계가 아니다)", () => {
    expect(packItemKind(item("metric", "search"), t)).toBe("<ask.source.search>");
  });
  it("다른 metric 근거(변경 영향 등)는 그대로 종류 · 출처", () => {
    expect(packItemKind(item("metric"), t)).toBe(`${evidenceKindLabel("metric")} · <ask.source.code>`);
    expect(packItemKind(item("code_span", "static"), t)).toBe(`${evidenceKindLabel("code_span")} · <ask.source.code>`);
  });
});
