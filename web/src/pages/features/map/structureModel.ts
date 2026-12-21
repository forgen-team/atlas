/**
 * 구조 지도 계산(화면과 떼어 시험한다).
 * - 상자를 칸으로 나눈다: 사용자 유형 → 화면 앱 → 서버 앱 → 공용·기타 앱 → DB → 외부 서비스(왼쪽에서 오른쪽).
 * - 앱 안으로 들어가면(app=<저장소 id>) 그 저장소 파일이 있는 기능만 남긴 기능 지도.
 * - 변경 기록 한 건: 바뀐 저장소와 그 변경 영향이 닿은 저장소, 그 사이 선.
 * - 상자·선에 대해 묻기: 고른 것을 말로 앞에 붙인 질문.
 */
import type { Feature, FeatureGroup, FeatureMap } from "../api";
import type { Box, BoxKind, Line, LineKind, Structure, UserEdit, UserType } from "./structureApi";

export const COLUMNS: ReadonlyArray<{ id: string; kinds: readonly BoxKind[] }> = [
  { id: "user", kinds: ["user"] },
  { id: "fe", kinds: ["fe"] },
  { id: "be", kinds: ["be"] },
  { id: "lib", kinds: ["lib", "other"] },
  { id: "db", kinds: ["db"] },
  { id: "ext", kinds: ["ext"] },
];

export const LINE_KINDS: readonly LineKind[] = ["use", "http", "db", "event", "import"];

/** 앱(저장소) 상자 — 두 번 누르면 그 앱의 기능 지도로 들어간다. */
export function isApp(kind: BoxKind): boolean { return kind === "fe" || kind === "be" || kind === "lib" || kind === "other"; }

/** 칸마다 상자: 외부 서비스는 부르는 파일이 많은 것 먼저, 나머지는 서버가 준 순서(이름순). 빈 칸은 뺀다. */
export function columnsOf(s: Structure): Array<{ id: string; boxes: Box[] }> {
  return COLUMNS.map((c) => {
    const boxes = s.nodes.filter((n) => c.kinds.includes(n.kind));
    if (c.id === "ext") { boxes.sort((a, b) => b.files - a.files || a.name.localeCompare(b.name)); }
    return { id: c.id, boxes };
  }).filter((c) => c.boxes.length > 0);
}

/** 외부 서비스 접기 상자의 id — 접혔을 때 「N개 더」, 펼쳤을 때 「접기」. */
export const MORE_BOX = "ext:*more";
/** 처음에 상자로 보일 외부 서비스 수(부르는 파일이 많은 것 먼저). */
export const EXT_SHOWN = 8;

/**
 * 외부 서비스가 많으면 앞 keep 개만 상자로 두고 나머지는 접기 상자 하나로 접는다. 접힌 상자로 가는 선은 접기 상자로 모은다.
 * pinned(고른 것·변경 강조에 걸린 것)는 접히지 않는다. 펼치면 끝에 접기 상자를 둔다.
 */
export function foldExt(columns: Array<{ id: string; boxes: Box[] }>, lines: Line[], open: boolean, pinned: Set<string>, keep = EXT_SHOWN): {
  columns: Array<{ id: string; boxes: Box[] }>; lines: Line[]; hidden: number;
} {
  const ext = columns.find((c) => c.id === "ext");
  if (!ext || ext.boxes.length <= keep + 1) { return { columns, lines, hidden: 0 }; }
  const more = (files: number): Box => ({ id: MORE_BOX, kind: "ext", name: "", sourceId: "", source: "", files, routes: 0, called: 0, tables: 0, owners: null, items: null, more: 0 });
  if (open) {
    return { columns: columns.map((c) => (c === ext ? { ...c, boxes: [...c.boxes, more(0)] } : c)), lines, hidden: 0 };
  }
  const shown = ext.boxes.filter((b, i) => i < keep || pinned.has(b.id));
  const hiddenIds = new Set(ext.boxes.filter((b) => !shown.includes(b)).map((b) => b.id));
  const folded = new Map<string, Line>();
  const out: Line[] = [];
  for (const l of lines) {
    if (!hiddenIds.has(l.from) && !hiddenIds.has(l.to)) { out.push(l); continue; }
    const from = hiddenIds.has(l.from) ? MORE_BOX : l.from;
    const to = hiddenIds.has(l.to) ? MORE_BOX : l.to;
    const id = `${from}>${to}:${l.kind}`;
    const prev = folded.get(id);
    folded.set(id, prev ? { ...prev, count: prev.count + l.count, distinct: prev.distinct + l.distinct } : { ...l, id, from, to });
  }
  return {
    columns: columns.map((c) => (c === ext ? { ...c, boxes: [...shown, more(hiddenIds.size)] } : c)),
    lines: [...out, ...folded.values()],
    hidden: hiddenIds.size,
  };
}

/** 한 상자에 닿는 선(나가는 것·들어오는 것). */
export function linesOf(edges: Line[], box: string): { out: Line[]; in: Line[] } {
  return { out: edges.filter((e) => e.from === box), in: edges.filter((e) => e.to === box) };
}

/** 앱 안 기능 지도: 그 저장소에 파일이 있는 기능, 그 기능이 든 묶음(멤버도 그 기능만), 두 끝이 다 그 안인 연결. */
export function appFeatureMap(sourceName: string, features: Feature[], groups: FeatureGroup[], map: FeatureMap): { features: Feature[]; groups: FeatureGroup[]; map: FeatureMap } {
  const inApp = features.filter((f) => f.sources.includes(sourceName));
  const ids = new Set(inApp.map((f) => f.id));
  const kept = groups
    .map((g) => ({ ...g, steps: g.steps.filter((s) => ids.has(s.id)), other: g.other.filter((id) => ids.has(id)) }))
    .filter((g) => g.steps.length + g.other.length > 0);
  const groupIds = new Set(kept.map((g) => g.id));
  const links = map.links.filter((l) => (!l.from || ids.has(l.from)) && (!l.to || ids.has(l.to)) && (l.from || l.to) && groupIds.has(l.fromGroup) && groupIds.has(l.toGroup));
  return { features: inApp, groups: kept, map: { groups: map.groups.filter((g) => groupIds.has(g.id)), links, shared: map.shared } };
}

/** 변경 영향이 닿은 파일들의 저장소 이름(시험 파일 빼고). */
export interface ImpactReach { source: string; test?: boolean }

/**
 * 변경 기록 한 건의 강조: 바뀐 저장소(changed), 영향이 닿은 다른 저장소(reached — 같은 저장소의 표 묶음 포함),
 * 바뀐 상자에 닿는 선과 닿은 상자끼리의 선(lines).
 */
export function changeMarks(s: Structure, sourceId: string, reach: ImpactReach[]): { changed: Set<string>; reached: Set<string>; lines: Set<string> } {
  const changed = new Set<string>();
  const reached = new Set<string>();
  const byName = new Map<string, Box[]>();
  for (const n of s.nodes) {
    if (n.kind === "user" || n.kind === "ext") { continue; }
    byName.set(n.source, [...(byName.get(n.source) ?? []), n]);
    if (n.sourceId === sourceId) { (isApp(n.kind) ? changed : reached).add(n.id); }
  }
  for (const r of reach) {
    if (r.test) { continue; }
    for (const n of byName.get(r.source) ?? []) {
      if (!changed.has(n.id)) { reached.add(n.id); }
    }
  }
  const on = (id: string) => changed.has(id) || reached.has(id);
  const lines = new Set(s.edges.filter((e) => (changed.has(e.from) || changed.has(e.to)) || (on(e.from) && on(e.to))).map((e) => e.id));
  return { changed, reached, lines };
}

/** 묻기 대상: 상자 하나 또는 선 하나. */
export type AskTarget = { kind: "box"; box: Box } | { kind: "line"; line: Line; from: Box | undefined; to: Box | undefined };

export type Say = (key: string, vars?: Record<string, string | number>) => string;

/** 고른 것을 말로 앞에 붙인 질문 — 묻기 화면(/answers?q=)이 그 말로 근거를 찾는다. */
export function askQuestion(target: AskTarget, question: string, say: Say): string {
  const q = question.trim();
  if (target.kind === "box") {
    const b = target.box;
    const items = (b.items ?? []).slice(0, 3).map((i) => i.label).join(", ");
    const about = say(`features.structure.ask_about.${b.kind}`, { name: b.name, source: b.source });
    return items ? `${about} (${items}) ${q}` : `${about} ${q}`;
  }
  const from = target.from?.name ?? target.line.from;
  const to = target.to?.name ?? target.line.to;
  return `${say(`features.structure.ask_line.${target.line.kind}`, { from, to })} ${q}`;
}

/** 설정 화면의 목록 → 저장할 것: 추정한 유형은 추정과 다른 것만(이름·앱·끔), 직접 더한 것은 통째로. */
export function editsOf(rows: UserType[]): UserEdit[] {
  const out: UserEdit[] = [];
  for (const u of rows) {
    if (!u.auto) {
      out.push({ id: u.id, name: u.name.trim(), apps: u.apps, off: u.off || undefined, added: true });
      continue;
    }
    const e: UserEdit = { id: u.id };
    if (u.name.trim() && u.name.trim() !== u.guessName) { e.name = u.name.trim(); }
    if (!sameSet(u.apps, u.guessApps ?? [])) { e.apps = u.apps; }
    if (u.off) { e.off = true; }
    if (e.name !== undefined || e.apps !== undefined || e.off) { out.push(e); }
  }
  return out;
}

function sameSet(a: string[], b: string[]): boolean {
  const x = new Set(a);
  return x.size === new Set(b).size && b.every((v) => x.has(v));
}
