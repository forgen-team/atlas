import { describe, expect, it } from "vitest";
import type { Feature, FeatureGroup, FeatureMap, MapLink } from "../api";
import type { Box, Line, Structure, UserType } from "../map/structureApi";
import { MORE_BOX, appFeatureMap, askQuestion, changeMarks, columnsOf, editsOf, foldExt, linesOf } from "../map/structureModel";

const box = (p: Partial<Box> & Pick<Box, "id" | "kind" | "name">): Box =>
  ({ sourceId: "", source: "", files: 0, routes: 0, called: 0, tables: 0, owners: null, items: null, more: 0, ...p });
const line = (from: string, to: string, kind: Line["kind"]): Line => ({ id: `${from}>${to}:${kind}`, from, to, kind, count: 1, distinct: 1 });

// 사용자 → 화면(shop-web) → 서버(shop-api) → DB(shop-api 표), 서버 → 바깥(slack, pg)
const s: Structure = {
  nodes: [
    box({ id: "src:api", kind: "be", name: "shop-api", sourceId: "api", source: "shop-api", files: 40, items: [{ label: "GET /orders", count: 3 }, { label: "POST /orders", count: 2 }] }),
    box({ id: "user:shop", kind: "user", name: "shop 사용자" }),
    box({ id: "ext:slack", kind: "ext", name: "slack", files: 1 }),
    box({ id: "db:api", kind: "db", name: "shop-api 표", sourceId: "api", source: "shop-api" }),
    box({ id: "src:web", kind: "fe", name: "shop-web", sourceId: "web", source: "shop-web", files: 20 }),
    box({ id: "ext:pg", kind: "ext", name: "pg", files: 5 }),
    box({ id: "src:batch", kind: "other", name: "shop-batch", sourceId: "batch", source: "shop-batch" }),
  ],
  edges: [
    line("user:shop", "src:web", "use"),
    line("src:web", "src:api", "http"),
    line("src:api", "db:api", "db"),
    line("src:api", "ext:slack", "http"),
    line("src:api", "ext:pg", "http"),
  ],
  users: [],
};

describe("columnsOf", () => {
  it("칸 순서는 사용자·화면·서버·공용·DB·바깥이고, 바깥은 부르는 파일이 많은 것 먼저", () => {
    const cols = columnsOf(s);
    expect(cols.map((c) => c.id)).toEqual(["user", "fe", "be", "lib", "db", "ext"]);
    expect(cols.find((c) => c.id === "lib")?.boxes.map((b) => b.id)).toEqual(["src:batch"]);
    expect(cols.find((c) => c.id === "ext")?.boxes.map((b) => b.name)).toEqual(["pg", "slack"]);
  });

  it("빈 칸은 뺀다", () => {
    expect(columnsOf({ ...s, nodes: s.nodes.filter((n) => n.kind !== "ext") }).map((c) => c.id)).not.toContain("ext");
  });
});

describe("linesOf", () => {
  it("나가는 선과 들어오는 선을 나눈다", () => {
    const { out, in: inn } = linesOf(s.edges, "src:api");
    expect(out.map((l) => l.to)).toEqual(["db:api", "ext:slack", "ext:pg"]);
    expect(inn.map((l) => l.from)).toEqual(["src:web"]);
  });
});

describe("changeMarks", () => {
  it("바뀐 저장소의 앱은 바뀐 곳, 같은 저장소의 표와 영향이 닿은 저장소는 영향, 그 사이 선을 강조한다", () => {
    const m = changeMarks(s, "api", [{ source: "shop-web" }, { source: "shop-batch", test: true }]);
    expect([...m.changed]).toEqual(["src:api"]);
    expect([...m.reached].sort()).toEqual(["db:api", "src:web"]);
    // 바뀐 곳에 닿는 선은 모두, 영향끼리의 선도
    expect(m.lines.has("src:web>src:api:http")).toBe(true);
    expect(m.lines.has("src:api>ext:pg:http")).toBe(true);
    // 시험 파일만 닿은 저장소와 사용자 선은 강조하지 않는다
    expect(m.reached.has("src:batch")).toBe(false);
    expect(m.lines.has("user:shop>src:web:use")).toBe(false);
  });
});

describe("askQuestion", () => {
  const say = (key: string, vars?: Record<string, string | number>) => `[${key}|${Object.values(vars ?? {}).join(",")}]`;

  it("상자: 종류별 머리말과 많이 쓰이는 것 셋을 질문 앞에 붙인다", () => {
    const api = s.nodes[0];
    expect(askQuestion({ kind: "box", box: api }, "  무슨 일을 해? ", say))
      .toBe("[features.structure.ask_about.be|shop-api,shop-api] (GET /orders, POST /orders) 무슨 일을 해?");
  });

  it("선: 양 끝 이름을 붙이고, 끝 상자를 모르면 id 를 쓴다", () => {
    const l = s.edges[1];
    expect(askQuestion({ kind: "line", line: l, from: s.nodes[4], to: undefined }, "왜 불러?", say))
      .toBe("[features.structure.ask_line.http|shop-web,src:api] 왜 불러?");
  });
});

describe("editsOf", () => {
  const auto = (p: Partial<UserType>): UserType =>
    ({ id: "user:shop", name: "shop 사용자", apps: ["web"], off: false, auto: true, edited: false, guessName: "shop 사용자", guessApps: ["web"], evidence: [], ...p });

  it("추정 그대로인 유형은 저장하지 않는다(앱 순서만 다른 것도)", () => {
    expect(editsOf([auto({}), auto({ id: "user:b", apps: ["b", "a"], guessApps: ["a", "b"] })])).toEqual([]);
  });

  it("추정과 다른 것만 저장한다", () => {
    expect(editsOf([auto({ name: " 손님 ", apps: ["web", "api"], off: true })]))
      .toEqual([{ id: "user:shop", name: "손님", apps: ["web", "api"], off: true }]);
    // 이름을 비우면 이름은 추정을 쓴다
    expect(editsOf([auto({ name: "  ", off: true })])).toEqual([{ id: "user:shop", off: true }]);
  });

  it("직접 더한 유형은 통째로 저장한다", () => {
    expect(editsOf([auto({ id: "user:c:1", name: "보험 담당자", apps: ["api"], auto: false })]))
      .toEqual([{ id: "user:c:1", name: "보험 담당자", apps: ["api"], off: undefined, added: true }]);
  });
});

describe("appFeatureMap", () => {
  const f = (id: string, sources: string[]) => ({ id, sources }) as unknown as Feature;
  const g = (id: string, steps: string[], other: string[] = []) => ({ id, steps: steps.map((x) => ({ id: x })), other }) as unknown as FeatureGroup;
  const link = (from: string, to: string, fromGroup: string, toGroup: string) =>
    ({ kind: "table", from, to, fromGroup, toGroup, via: "t", viaName: "", fromFile: "", toFile: "" }) as MapLink;

  it("그 저장소에 파일이 있는 기능, 그 기능이 든 묶음, 두 끝이 다 안인 연결만 남긴다", () => {
    const features = [f("order", ["shop-api", "shop-web"]), f("cart", ["shop-web"]), f("refund", ["shop-api"])];
    const groups = [g("buy", ["order", "cart"]), g("after", [], ["refund"]), g("web-only", ["cart"])];
    const map: FeatureMap = {
      groups: [{ id: "buy", name: "구매", count: 2 }, { id: "after", name: "사후", count: 1 }, { id: "web-only", name: "화면", count: 1 }],
      links: [link("order", "refund", "buy", "after"), link("order", "cart", "buy", "buy"), link("cart", "order", "web-only", "buy")],
      shared: [],
    };
    const out = appFeatureMap("shop-api", features, groups, map);
    expect(out.features.map((x) => x.id)).toEqual(["order", "refund"]);
    expect(out.groups.map((x) => x.id)).toEqual(["buy", "after"]);
    expect(out.groups[0].steps.map((x) => x.id)).toEqual(["order"]);
    expect(out.map.groups.map((x) => x.id)).toEqual(["buy", "after"]);
    expect(out.map.links).toHaveLength(1);
  });
});

describe("foldExt", () => {
  // 바깥 서비스 5개(파일 많은 순 e0..e4), 앞 2개만 보이게
  const ext = [5, 4, 3, 2, 1].map((files, i) => box({ id: `ext:e${i}`, kind: "ext", name: `e${i}`, files }));
  const cols = [{ id: "app", boxes: [box({ id: "src:api", kind: "be", name: "api" })] }, { id: "ext", boxes: ext }];
  const ls = ext.map((e) => line("src:api", e.id, "http"));

  it("앞 keep 개만 남기고 나머지는 접기 상자 하나로, 선은 그 상자로 모은다", () => {
    const r = foldExt(cols, ls, false, new Set(), 2);
    expect(r.hidden).toBe(3);
    expect(r.columns[1].boxes.map((b) => b.id)).toEqual(["ext:e0", "ext:e1", MORE_BOX]);
    expect(r.columns[1].boxes[2].files).toBe(3);
    const toMore = r.lines.filter((l) => l.to === MORE_BOX);
    expect(toMore).toHaveLength(1);
    expect(toMore[0].count).toBe(3);
  });

  it("고른 상자·강조된 상자는 접히지 않는다", () => {
    const r = foldExt(cols, ls, false, new Set(["ext:e4"]), 2);
    expect(r.columns[1].boxes.map((b) => b.id)).toEqual(["ext:e0", "ext:e1", "ext:e4", MORE_BOX]);
    expect(r.hidden).toBe(2);
  });

  it("펼치면 전부 두고 끝에 접기 상자, 적으면 그대로", () => {
    const open = foldExt(cols, ls, true, new Set(), 2);
    expect(open.columns[1].boxes.map((b) => b.id)).toEqual([...ext.map((b) => b.id), MORE_BOX]);
    expect(open.lines).toBe(ls);
    expect(foldExt(cols, ls, false, new Set(), 4).columns).toBe(cols);
  });
});
