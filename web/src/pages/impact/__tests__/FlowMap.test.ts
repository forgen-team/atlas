import { describe, expect, it } from "vitest";
import type { AnswerSentence, Flow } from "../api";
import { firstSentence, headOf, layoutFlow, orthoPath, routeCross } from "../FlowMap";
import { areasByPlace, ownersShort, placeFn, problemRows } from "../Problems";

const s = (section: AnswerSentence["section"], area?: string, text = "x"): AnswerSentence => ({ section, text, grade: "code", refs: [], ...(area !== undefined ? { area } : {}) });

describe("headOf", () => {
  it("AI 요약이 있으면 그것, 없으면 원문 앞부분(백틱 없이, 띄어쓰기에서 자름)", () => {
    expect(headOf({ ...s("impact"), headline: " 결제수단에 포인트 추가 " })).toBe("결제수단에 포인트 추가");
    expect(headOf(s("impact", "A", "짧은 원문"))).toBe("짧은 원문");
    expect(headOf(s("impact", "A", "수금 화면이 `postReceiptV2` 를 불러 결제수단 목록을 서버로 보낸다."))).toBe("수금 화면이 postReceiptV2 를 불러 결제수단 목록을 서버로 보낸다.");
  });
});

describe("firstSentence", () => {
  it("첫 문장만", () => {
    expect(firstSentence("수금 화면이 닿습니다. 먼저 정할 것이 있습니다.")).toBe("수금 화면이 닿습니다.");
    expect(firstSentence("마침표 없는 답")).toBe("마침표 없는 답");
  });
});

describe("layoutFlow", () => {
  const flow: Flow = {
    stations: [{ layer: "srv", names: ["save"] }, { layer: "ui", names: ["post"] }, { layer: "data", names: ["orders"] }],
    areas: [
      { name: "B", station: "srv", kind: "code", layer: "srv" },
      { name: "C", station: "srv", kind: "table", layer: "srv" },
      { name: "S", station: "ui", kind: "code", start: true, layer: "ui" },
      { name: "N", layer: "srv" },
    ],
  };
  it("정거장은 화면 → 서버 → 데이터 순, 카드는 바꾸는 곳 먼저·정할 것·위험이 많은 순, 안 닿는 곳과 이름 없는 문장(기타)은 끝 열", () => {
    const L = layoutFlow([s("impact", "B"), s("risk", "C"), s("decide", "C"), s("impact", "S"), s("impact", "N"), s("impact"), s("test", "B"), s("people")], flow);
    expect(L.stations.map((x) => [x.layer, x.cards.map((c) => c.name)])).toEqual([["ui", ["S"]], ["srv", ["C", "B"]], ["data", []]]);
    expect(L.unreached.map((c) => c.name)).toEqual(["N", ""]);
    // 카드 줄: 정할 것 → 위험 → 고칠 곳, 테스트·사람은 카드에 없다
    expect(L.stations[1]!.cards[0]!.lines.map((l) => l.x.section)).toEqual(["decide", "risk"]);
    expect(L.tests).toHaveLength(1);
    expect(L.people).toHaveLength(1);
  });
  it("흐름이 없으면(실행이 지워진 답) 정거장 없이 카드만", () => {
    const L = layoutFlow([s("impact", "B"), s("impact")], undefined);
    expect(L.stations).toEqual([]);
    expect(L.loose.map((c) => c.name)).toEqual(["B", ""]);
  });
});

describe("routeCross", () => {
  // 1열 카드(0~300), 2열 카드(348~648, 그 열의 세로줄은 332·가지는 top+20)
  const ui = { left: 0, right: 300, top: 100, bottom: 190 };
  const srv = { left: 348, right: 648, top: 300, bottom: 400 };
  const count = () => { const m = new Map<number, number>(); return (b: number) => { const j = m.get(b) ?? 0; m.set(b, j + 1); return j; }; };
  it("왼쪽 → 오른쪽: 세로 구간은 세로줄보다 왼쪽 틈, 대상 왼쪽 면 아랫부분(가지 높이 아래)으로 가로로 들어간다", () => {
    const pts = routeCross(ui, srv, count());
    const lane = pts[1]![0];
    expect(lane).toBeGreaterThan(ui.right);
    expect(lane).toBeLessThan(srv.left - 16);
    const [endX, endY] = pts[pts.length - 1]!;
    expect(endX).toBe(srv.left - 1);
    expect(endY).toBeGreaterThanOrEqual(srv.top + 36);
    expect(pts[pts.length - 2]![1]).toBe(endY);
  });
  it("같은 틈의 선은 레인이 나란히 벌어진다", () => {
    const lane = count();
    const a = routeCross(ui, srv, lane), b = routeCross(ui, { ...srv, top: 420, bottom: 500 }, lane);
    expect(b[1]![0] - a[1]![0]).toBe(5);
  });
  it("양방향 선이 같은 틈을 쓰면 레인을 나눠 쓴다", () => {
    const lane = count();
    const a = routeCross(ui, srv, lane), b = routeCross(srv, ui, lane);
    expect(a[1]![0]).not.toBe(b[1]![0]);
  });
  it("오른쪽 → 왼쪽: 출발 카드 왼쪽 면 아랫부분에서 나와 대상 오른쪽 면으로", () => {
    const pts = routeCross(srv, ui, count());
    expect(pts[0]).toEqual([srv.left, srv.bottom - 14]);
    expect(pts[pts.length - 1]).toEqual([ui.right + 1, ui.top + 14]);
  });
  it("orthoPath: 모서리는 둥글게, 끝은 직선", () => {
    expect(orthoPath([[0, 0], [10, 0], [10, 20]])).toBe("M0,0 L5,0 Q10,0 10,5 L10,20");
  });
});

describe("problemRows", () => {
  const r = (section: AnswerSentence["section"], grade: string, refs: number, area = "A"): AnswerSentence => ({ section, text: `${section}-${grade}-${refs}`, grade, refs: Array.from({ length: refs }, (_, k) => k + 1), area });
  it("정할 것·위험을 하나도 빼지 않고: 정할 것 → 확인된 위험 → 추정 위험, 같은 묶음은 근거 많은 순(같으면 답 순서)", () => {
    const items = [r("impact", "code", 9), r("risk", "inferred", 5), r("risk", "code", 1), r("decide", "inferred", 1), r("risk", "code", 3), r("test", "code", 2), r("decide", "code", 4), r("risk", "inferred", 5), r("people", "inferred", 1)];
    const rows = problemRows(items);
    expect(rows.map((x) => x.line.i)).toEqual([6, 3, 4, 2, 1, 7]);
    // 25개여도 자르지 않는다
    expect(problemRows(Array.from({ length: 25 }, () => r("risk", "code", 1)))).toHaveLength(25);
  });
  it("담당자는 같은 번호의 byItem, 없으면(옛 스레드) 빈 칸", () => {
    const items = [r("impact", "code", 1), r("risk", "code", 1)];
    expect(problemRows(items, { byItem: [[], [{ identityId: "a", displayName: "Alice" }]], people: [] })[0]!.owners.map((p) => p.displayName)).toEqual(["Alice"]);
    expect(problemRows(items)[0]!.owners).toEqual([]);
  });
});

describe("placeFn · areasByPlace", () => {
  const name = (l: string) => ({ ui: "화면", srv: "서버", data: "데이터" })[l]!;
  const flow: Flow = {
    stations: [{ layer: "srv", names: ["save"] }, { layer: "data", names: ["orders"] }],
    areas: [
      // 근거는 서버에 많지만 카드는 데이터 정거장에 걸린다 → 「어디」도 데이터
      { name: "수리비 문서", station: "data", kind: "table", layer: "srv" },
      { name: "선수금", station: "srv", kind: "code", layer: "srv" },
      { name: "매출 분석", layer: "ui" },
    ],
  };
  it("카드가 실제로 걸린 칸: 정거장이면 그 층, 아니면 호출로 안 닿는 곳 · 카드 칩과 같은 층, 정거장 없는 답이면 빈칸", () => {
    const place = placeFn(flow, name, "호출로 안 닿는 곳");
    expect(place("수리비 문서")).toBe("데이터");
    expect(place("선수금")).toBe("서버");
    expect(place("매출 분석")).toBe("호출로 안 닿는 곳 · 화면");
    expect(place("")).toBe("호출로 안 닿는 곳");
    expect(placeFn(undefined, name, "호출로 안 닿는 곳")("선수금")).toBe("");
  });
  it("칸별로 묶어 '서버 · a, b / 데이터 · c'", () => {
    const place = placeFn(flow, name, "호출로 안 닿는 곳");
    expect(areasByPlace(["선수금", "수리비 문서", "매출 분석"], place)).toBe("서버 · 선수금 / 데이터 · 수리비 문서 / 호출로 안 닿는 곳 · 화면 · 매출 분석");
    expect(areasByPlace(["선수금"], placeFn(undefined, name, "x"))).toBe("선수금");
    expect(areasByPlace([], place)).toBe("");
  });
});

describe("ownersShort", () => {
  it("첫 사람 + 외 n, 한 명이면 이름만, 없으면 빈칸", () => {
    const more = (n: number) => `외 ${n}`;
    expect(ownersShort(["WooJin", "Taejung Heo"], more)).toBe("WooJin 외 1");
    expect(ownersShort(["오윤진"], more)).toBe("오윤진");
    expect(ownersShort([], more)).toBe("");
  });
});
