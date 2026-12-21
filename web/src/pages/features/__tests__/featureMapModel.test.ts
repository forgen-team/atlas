import { describe, expect, it } from "vitest";
import type { FeatureMap, MapLink } from "../api";
import { degrees, evidenceOf, featureEdges, groupEdges, linksByNeighbor, regionId } from "../map/featureMapModel";

const link = (p: Partial<MapLink> & Pick<MapLink, "kind" | "from" | "fromGroup" | "toGroup" | "via">): MapLink =>
  ({ to: "", viaName: "", fromFile: "", toFile: "", ...p }) as MapLink;

// 접수(desk) → 수금(pay): 표 visit 를 접수가 쓰고 수금이 읽음. 수금 화면이 접수 API 를 부름. 접수가 보낸 이벤트를 연락(crm) 파일이 받음.
const map: FeatureMap = {
  groups: [{ id: "desk", name: "접수", count: 2 }, { id: "pay", name: "수금", count: 1 }, { id: "crm", name: "연락", count: 1 }],
  links: [
    link({ kind: "table", from: "reception", to: "receipt", fromGroup: "desk", toGroup: "pay", via: "visit" }),
    link({ kind: "table", from: "booking", to: "receipt", fromGroup: "desk", toGroup: "pay", via: "visit" }),
    link({ kind: "screen", from: "receipt", to: "reception", fromGroup: "pay", toGroup: "desk", via: "fe:pay/Receipt.vue", viaName: "수금 화면" }),
    link({ kind: "event", from: "reception", fromGroup: "desk", toGroup: "crm", via: "appointment-created", toFile: "be:crm/on-appointment.ts" }),
    link({ kind: "table", from: "reception", to: "booking", fromGroup: "desk", toGroup: "desk", via: "slot" }),
  ],
  shared: [],
};

describe("featureEdges", () => {
  it("고른 기능의 연결을 상대마다 합치고 방향을 둘 다 남긴다", () => {
    const { edges, links } = featureEdges(map, "reception");
    expect(links).toHaveLength(4);
    const byOther = new Map(edges.map((e) => [e.other, e]));
    // receipt 와는 표로 보내고(out) 화면으로 받는다(in)
    expect(byOther.get("receipt")).toMatchObject({ out: true, in: true, kinds: { table: 1, screen: 1, event: 0 } });
    // 기능이 아닌 끝(이벤트 핸들러 파일)은 그 묶음 영역으로 접는다
    expect(byOther.get(regionId("crm"))).toMatchObject({ out: true, in: false, kinds: { table: 0, screen: 0, event: 1 } });
    expect(byOther.get("booking")).toMatchObject({ out: true, in: false });
  });

  it("연결이 없는 기능은 빈 목록", () => {
    expect(featureEdges(map, "nobody")).toEqual({ edges: [], links: [] });
  });
});

describe("degrees", () => {
  it("기능마다 서로 다른 상대 수(양쪽 모두 센다, 기능 아닌 끝은 상대로만)", () => {
    const d = degrees(map);
    expect(d.get("reception")).toBe(3); // receipt, booking, crm 파일
    expect(d.get("receipt")).toBe(2); // reception, booking
    expect(d.get("booking")).toBe(2); // receipt, reception
  });
});

describe("groupEdges·linksByNeighbor", () => {
  it("묶음 사이 선은 우세한 방향으로, 같은 묶음 안은 뺀다", () => {
    const edges = groupEdges(map);
    const deskPay = edges.find((e) => e.id === "desk~pay");
    expect(deskPay).toMatchObject({ a: "desk", b: "pay", forward: 2, backward: 1, strength: 3 });
    expect(edges.some((e) => e.a === e.b)).toBe(false);
  });

  it("묶음의 이웃은 강한 순, 같은 묶음 안은 끝에", () => {
    expect(linksByNeighbor(map, "desk").map((n) => n.group)).toEqual(["pay", "crm", "desk"]);
  });
});

describe("evidenceOf", () => {
  it("같은 종류·통로를 한 줄로 합친다", () => {
    const ev = evidenceOf(map.links.filter((l) => l.via === "visit"));
    expect(ev).toEqual([{ kind: "table", via: "visit", viaName: "", from: ["reception", "booking"], to: ["receipt"], count: 2 }]);
  });
});
