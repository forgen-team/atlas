import { describe, expect, it } from "vitest";
import type { ImpactGraph, ImpactNode } from "../impact/api";
import { GRAPH_LIMIT, NODE_W, OTHER, PER_COLUMN, buildImpactGraph, evidencePath, hoverPath, layoutImpactGraph } from "../impact/impactGraphModel";

const node = (id: string, source: string, path: string, depth: number, score: number, via?: ImpactNode["via"], symbol?: string): ImpactNode =>
  ({ id, fileId: 0, source, path, depth, score, via, symbol });

const seedA = node("s1", "be", "src/pay/service.ts", 0, 1, undefined, "src/pay/service.ts#calcDiscount");
const seedA2 = node("s2", "be", "src/pay/service.ts", 0, 1, undefined, "src/pay/service.ts#refund");
const routes = node("s3", "be", "src/pay/routes.ts", 1, 0.8, { from: "s1", kind: "call_resolved", certainty: "static" }, "src/pay/routes.ts#payRoute");
const table = node("f4", "be", "src/stats/report.ts", 1, 0.5, { from: "s1", kind: "db_shared", certainty: "static", detail: "payments" });
const fe = node("s5", "fe", "src/api/pay.ts", 2, 0.4, { from: "s3", kind: "http", certainty: "string_match", cross: true }, "src/api/pay.ts#fetchPay");
const folded = node("f6", "be", "src/common/log.ts", 2, 0.05, { from: "s3", kind: "import", certainty: "static" });

function graph(extra: Partial<ImpactGraph> = {}): ImpactGraph {
  return {
    seeds: [seedA, seedA2], nodes: [routes, table, fe], uses: [], notes: [], truncated: false, policies: [],
    related: [node("f7", "be", "src/pay/validate.ts", 1, 0.16, { from: "s1", kind: "sibling", certainty: "related" })],
    coupled: [{ source: "be", path: "src/pay/constants.ts", with: "src/pay/service.ts", support: 6, confidence: 0.8, staticAlso: false, window: "365d" }],
    ranked: [
      { source: "be", sourceId: "B", path: "src/pay/routes.ts", score: 2, reasons: ["node"] },
      { source: "fe", sourceId: "F", path: "src/api/pay.ts", score: 0.5, reasons: ["node"] },
    ],
    tests: { files: [], untested: [] }, unseen: { counts: {}, items: [], always: [] },
    stats: { seeds: 2, nodes: 3, files: 4, sources: 2, byDepth: {}, byCertainty: {}, components: [], crossSources: 1 },
    ...extra,
  };
}

describe("buildImpactGraph", () => {
  it("puts files in depth columns with the rest on the right, one node per file with its symbol count", () => {
    const m = buildImpactGraph(graph());
    expect(m.columns.map((c) => c.label)).toEqual(["바꾼 파일", "깊이 1", "깊이 2", "그 밖"]);
    expect(m.columns[0].files).toHaveLength(1);
    expect(m.columns[0].files[0].symbols).toEqual(["src/pay/service.ts#calcDiscount", "src/pay/service.ts#refund"]);
    expect(m.columns[3].key).toBe(OTHER);
    expect(m.columns[3].files.map((f) => f.path).sort()).toEqual(["src/pay/constants.ts", "src/pay/validate.ts"]);
  });

  it("colours by reason and weights by ranked score", () => {
    const m = buildImpactGraph(graph());
    const f = (p: string) => [...m.files.values()].find((x) => x.path === p)!;
    expect(f("src/pay/routes.ts").reason).toBe("call");
    expect(f("src/stats/report.ts").reason).toBe("db");
    expect(f("src/pay/constants.ts").reason).toBe("coupled");
    expect(f("src/pay/validate.ts").reason).toBe("related");
    expect(f("src/pay/routes.ts").weight).toBe(1);
    expect(f("src/api/pay.ts").weight).toBe(0.25);
    expect(f("src/stats/report.ts").weight).toBe(0.125); // 순위 밖: 0.5(걸은 점수) × 0.5(가장 낮은 순위 점수) / 2
    expect(f("src/pay/service.ts").seed).toBe(true);
  });

  it("weights by the walk score when the result has no ranking", () => {
    const m = buildImpactGraph(graph({ ranked: [] }));
    const f = (p: string) => [...m.files.values()].find((x) => x.path === p)!;
    expect(f("src/pay/routes.ts").weight).toBe(1);
    expect(f("src/stats/report.ts").weight).toBeCloseTo(0.625);
  });

  it("draws static edges solid and weaker ones dashed, between files", () => {
    const m = buildImpactGraph(graph());
    const e = (to: string) => m.edges.find((x) => x.to.endsWith(to))!;
    expect(e("routes.ts")).toMatchObject({ from: "be:src/pay/service.ts", dashed: false, reason: "call" });
    expect(e("api/pay.ts")).toMatchObject({ from: "be:src/pay/routes.ts", dashed: true, certainty: "string_match" });
    expect(e("constants.ts")).toMatchObject({ from: "be:src/pay/service.ts", dashed: true, reason: "coupled" });
    expect(e("validate.ts").dashed).toBe(true);
  });

  it("keeps a file in its shallowest column and shows graph.more nodes faded", () => {
    const again = node("s8", "be", "src/pay/routes.ts", 2, 0.3, { from: "s5", kind: "call_resolved", certainty: "static" });
    const m = buildImpactGraph({ ...graph({ nodes: [routes, table, fe, again] }), more: [folded] } as ImpactGraph);
    const r = m.files.get("be:src/pay/routes.ts")!;
    expect(r.column).toBe("1");
    expect(r.nodes).toHaveLength(2);
    expect(m.files.get("be:src/common/log.ts")).toMatchObject({ folded: true, column: "2" });
    expect(r.folded).toBe(false);
  });

  it("groups each column by repository, best group first", () => {
    const nodes = [
      node("a", "be", "a.ts", 1, 0.3, { from: "s1", kind: "import", certainty: "static" }),
      node("b", "fe", "b.ts", 1, 0.9, { from: "s1", kind: "import", certainty: "static" }),
      node("c", "be", "c.ts", 1, 0.5, { from: "s1", kind: "import", certainty: "static" }),
      node("d", "fe", "d.ts", 1, 0.1, { from: "s1", kind: "import", certainty: "static" }),
    ];
    const m = buildImpactGraph(graph({ nodes, ranked: [], related: [], coupled: [] }));
    expect(m.columns[1].files.map((f) => f.path)).toEqual(["b.ts", "d.ts", "c.ts", "a.ts"]);
  });

  it("shows only the top files of each column when there are many, and all once expanded", () => {
    const nodes = Array.from({ length: GRAPH_LIMIT + 5 }, (_, i) => node(`n${i}`, "be", `f${String(i).padStart(3, "0")}.ts`, 1, i / 100, { from: "s1", kind: "import", certainty: "static" }));
    const m = buildImpactGraph(graph({ nodes, ranked: [], related: [], coupled: [] }));
    expect(m.collapsible).toBe(true);
    const col = m.columns[1];
    expect(col.files).toHaveLength(PER_COLUMN);
    expect(col.hidden).toBe(GRAPH_LIMIT + 5 - PER_COLUMN);
    expect(col.files[0].path).toBe("f064.ts");
    expect(m.edges.every((e) => col.files.some((f) => f.key === e.to))).toBe(true);
    const open = buildImpactGraph(graph({ nodes, ranked: [], related: [], coupled: [] }), new Set(["1"]));
    expect(open.columns[1].files).toHaveLength(GRAPH_LIMIT + 5);
    expect(open.columns[1].hidden).toBe(0);
  });
});

describe("layoutImpactGraph", () => {
  it("keeps four columns (바꾼 파일 · 깊이 1 · 깊이 2 · 그 밖) within 920px so they fit the wide page (QA-30)", () => {
    const nodes = [1, 2].map((d) => node(`d${d}`, "be", `f${d}.ts`, d, 0.5, { from: "s1", kind: "import", certainty: "static" }));
    const items = layoutImpactGraph(buildImpactGraph(graph({ nodes, ranked: [], related: [node("o1", "be", "other.ts", 0, 0.1)], coupled: [] })));
    expect(new Set(items.map((i) => i.x)).size).toBe(4);
    const right = Math.max(...items.map((i) => i.x)) + NODE_W;
    expect(right).toBeLessThanOrEqual(920);
  });

  it("never overlaps boxes in a column and adds a +k button for folded columns", () => {
    const nodes = Array.from({ length: GRAPH_LIMIT + 1 }, (_, i) => node(`n${i}`, i % 2 ? "be" : "fe", `f${i}.ts`, 1 + (i % 2), i / 100, { from: "s1", kind: "import", certainty: "static" }));
    const items = layoutImpactGraph(buildImpactGraph(graph({ nodes, ranked: [], related: [], coupled: [] })));
    const byCol = new Map<number, typeof items>();
    for (const it of items) { byCol.set(it.x, [...(byCol.get(it.x) ?? []), it]); }
    for (const col of byCol.values()) {
      for (let i = 1; i < col.length; i++) { expect(col[i].y).toBeGreaterThanOrEqual(col[i - 1].y + col[i - 1].h); }
    }
    expect(items.filter((i) => i.kind === "more").map((i) => i.label)).toEqual([`+${31 - PER_COLUMN}개`, `+${30 - PER_COLUMN}개`]);
    expect(new Set(items.filter((i) => i.kind === "header").map((i) => i.x)).size).toBe(3);
  });
});

describe("evidencePath", () => {
  it("walks back from a node to the changed one", () => {
    const m = buildImpactGraph(graph());
    expect(evidencePath(fe, m.byId).map((n) => n.id)).toEqual(["s1", "s3", "s5"]);
  });

  it("spells out the whole path for hovering", () => {
    const m = buildImpactGraph(graph());
    expect(hoverPath(m.files.get("fe:src/api/pay.ts")!, m.byId)).toBe("fe · src/api/pay.ts\nservice.ts#calcDiscount → routes.ts#payRoute → pay.ts#fetchPay");
    expect(hoverPath(m.files.get("be:src/pay/constants.ts")!, m.byId)).toContain("service.ts 와 함께 6번 바뀜");
  });
});
