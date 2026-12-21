/**
 * 기능 지도 계산(화면과 떼어 시험한다).
 * - 묶음 영역 안에 기능을 다 놓는다. 처음에는 선 없이 기능마다 이어진 상대 수(degrees)만 보인다.
 * - 기능을 고르면 그 기능의 연결(featureEdges) — 다른 묶음 기능까지 — 을 선으로 그린다.
 * - 묶음을 고르면 그 묶음과 이어진 묶음(linksByNeighbor)을 선으로 그린다.
 * - 근거: (종류, via) 로 묶어 기능 목록으로 — 수백 개 연결이 수십 줄로 읽힌다.
 */
import type { FeatureGroup, FeatureMap, MapLink, MapLinkKind } from "../api";

export const KINDS: readonly MapLinkKind[] = ["table", "screen", "event"];

/** 연결의 끝 — 기능 id, 기능이 아니면(이벤트 핸들러 등) 파일 키. */
export function fromEnd(l: MapLink): string { return l.from || l.fromFile || ""; }
export function toEnd(l: MapLink): string { return l.to || l.toFile || ""; }

export type KindCount = Record<MapLinkKind, number>;
const emptyKinds = (): KindCount => ({ table: 0, screen: 0, event: 0 });
const pairKey = (l: MapLink) => `${fromEnd(l)}\u0000${toEnd(l)}`;

/** 두 묶음 사이 선 하나. a·b 는 이름 순이 아니라 기능 쌍이 더 많은 방향(a → b). */
export interface GroupEdge {
  id: string;
  a: string;
  b: string;
  /** a → b, b → a 의 기능 쌍 수 */
  forward: number;
  backward: number;
  /** 이어진 기능 쌍 수(두 방향 합) */
  strength: number;
  /** 종류마다 이어진 기능 쌍 수 */
  kinds: KindCount;
  links: MapLink[];
}

export function edgeId(a: string, b: string): string { return a < b ? `${a}~${b}` : `${b}~${a}`; }

/** 쌍 세기 도우미: 종류별·방향별로 서로 다른 기능 쌍을 센다. */
class PairCounter {
  private all = new Set<string>();
  private byKind: Record<MapLinkKind, Set<string>> = { table: new Set(), screen: new Set(), event: new Set() };
  add(l: MapLink) { const p = pairKey(l); this.all.add(p); this.byKind[l.kind].add(p); }
  get size() { return this.all.size; }
  kinds(): KindCount { return { table: this.byKind.table.size, screen: this.byKind.screen.size, event: this.byKind.event.size }; }
}

/** 묶음 사이 선(같은 묶음 안 연결은 빼고) — 강한 것 먼저. */
export function groupEdges(map: FeatureMap): GroupEdge[] {
  const by = new Map<string, { lo: string; hi: string; links: MapLink[]; all: PairCounter; up: PairCounter; down: PairCounter }>();
  for (const l of map.links) {
    if (l.fromGroup === l.toGroup) { continue; }
    const [lo, hi] = l.fromGroup < l.toGroup ? [l.fromGroup, l.toGroup] : [l.toGroup, l.fromGroup];
    const id = edgeId(lo, hi);
    let e = by.get(id);
    if (!e) {
      e = { lo, hi, links: [], all: new PairCounter(), up: new PairCounter(), down: new PairCounter() };
      by.set(id, e);
    }
    e.links.push(l);
    e.all.add(l);
    (l.fromGroup === lo ? e.up : e.down).add(l);
  }
  return [...by.entries()]
    .map(([id, e]) => {
      const flip = e.down.size > e.up.size;
      return {
        id,
        a: flip ? e.hi : e.lo,
        b: flip ? e.lo : e.hi,
        forward: flip ? e.down.size : e.up.size,
        backward: flip ? e.up.size : e.down.size,
        strength: e.all.size,
        kinds: e.all.kinds(),
        links: e.links,
      };
    })
    .sort((x, y) => y.strength - x.strength || x.id.localeCompare(y.id));
}

/** 근거 한 줄: 같은 종류·via 의 연결을 합친 것(from·to 는 끝 id — 이름은 화면이 붙인다). */
export interface Evidence {
  kind: MapLinkKind;
  via: string;
  viaName?: string;
  from: string[];
  to: string[];
  /** 이 줄에 든 연결 수 */
  count: number;
}

/** 연결 목록 → 근거 줄(연결이 많은 줄 먼저). */
export function evidenceOf(links: MapLink[]): Evidence[] {
  const by = new Map<string, Evidence>();
  for (const l of links) {
    const k = `${l.kind}\u0000${l.via}`;
    let ev = by.get(k);
    if (!ev) {
      ev = { kind: l.kind, via: l.via, viaName: l.viaName, from: [], to: [], count: 0 };
      by.set(k, ev);
    }
    ev.count += 1;
    const f = fromEnd(l);
    const t = toEnd(l);
    if (f && !ev.from.includes(f)) { ev.from.push(f); }
    if (t && !ev.to.includes(t)) { ev.to.push(t); }
  }
  return [...by.values()].sort((x, y) => y.count - x.count || KINDS.indexOf(x.kind) - KINDS.indexOf(y.kind) || x.via.localeCompare(y.via));
}

/** 묶음 기능 id 를 일 순서대로(코드로 순서가 확인된 단계 → 약한 단계 → 그 밖의 기능) — 묶음 화면(GroupPane)과 같은 순서. */
export function membersOf(g: FeatureGroup): string[] {
  return [...g.steps.filter((s) => !s.weak).map((s) => s.id), ...g.steps.filter((s) => s.weak).map((s) => s.id), ...g.other];
}

/** 묶음 g 에 닿는 연결을 상대 묶음별로(같은 묶음 안은 g 자신). 강한 상대 먼저. */
export function linksByNeighbor(map: FeatureMap, g: string): Array<{ group: string; links: MapLink[]; strength: number }> {
  const by = new Map<string, { links: MapLink[]; all: PairCounter }>();
  for (const l of map.links) {
    if (l.fromGroup !== g && l.toGroup !== g) { continue; }
    const other = l.fromGroup === g ? l.toGroup : l.fromGroup;
    let e = by.get(other);
    if (!e) { e = { links: [], all: new PairCounter() }; by.set(other, e); }
    e.links.push(l);
    e.all.add(l);
  }
  return [...by.entries()]
    .map(([group, e]) => ({ group, links: e.links, strength: e.all.size }))
    .sort((x, y) => (x.group === g ? 1 : 0) - (y.group === g ? 1 : 0) || y.strength - x.strength || x.group.localeCompare(y.group));
}

/** 파일 키("<source>:<path>")의 보이는 이름: 마지막 두 단계. */
export function fileLabel(key: string): string {
  const path = key.slice(key.indexOf(":") + 1);
  return path.split("/").slice(-2).join("/");
}

/** 고른 기능 f 의 선 하나: 상대 끝(기능 id, 기능이 아니면 그 묶음 영역 id)과 방향. */
export interface FeatureEdge {
  other: string;
  /** f 가 보내는 쪽(f → other)인 연결이 있나, 받는 쪽인 연결이 있나 */
  out: boolean;
  in: boolean;
  kinds: KindCount;
  links: MapLink[];
}

export const regionId = (g: string) => `group:${g}`;

/** 기능 f 에 닿는 연결을 상대 끝마다 합친다. 기능 아닌 끝(이벤트 핸들러)은 그 묶음 영역으로 접는다. */
export function featureEdges(map: FeatureMap, f: string): { edges: FeatureEdge[]; links: MapLink[] } {
  const by = new Map<string, FeatureEdge>();
  const links: MapLink[] = [];
  for (const l of map.links) {
    const out = l.from === f;
    const inn = l.to === f;
    if (!out && !inn) { continue; }
    links.push(l);
    const other = out ? (l.to || regionId(l.toGroup)) : (l.from || regionId(l.fromGroup));
    if (other === f) { continue; }
    let e = by.get(other);
    if (!e) { e = { other, out: false, in: false, kinds: emptyKinds(), links: [] }; by.set(other, e); }
    e.out ||= out;
    e.in ||= inn;
    e.kinds[l.kind] += 1;
    e.links.push(l);
  }
  return { edges: [...by.values()], links };
}

/** 기능마다 이어진 상대 수(지도 상자의 작은 숫자). */
export function degrees(map: FeatureMap): Map<string, number> {
  const by = new Map<string, Set<string>>();
  const add = (a: string, b: string) => {
    let s = by.get(a);
    if (!s) { s = new Set(); by.set(a, s); }
    s.add(b);
  };
  for (const l of map.links) {
    const f = fromEnd(l);
    const t = toEnd(l);
    if (!f || !t || f === t) { continue; }
    if (l.from) { add(l.from, t); }
    if (l.to) { add(l.to, f); }
  }
  return new Map([...by.entries()].map(([k, v]) => [k, v.size]));
}
