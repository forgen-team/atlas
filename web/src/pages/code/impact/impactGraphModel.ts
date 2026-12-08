import { t, type MessageKey } from "@/src/shared/i18n";
import type { Certainty, Coupled, ImpactGraph, ImpactNode, RankedFile } from "./api";

/**
 * 영향 층 그래프 모델: 결과 JSON → 열(깊이)·파일 노드·엣지·화면 위치.
 * 열 = 깊이(0 바꾼 파일, 1, 2 …) + 맨 오른쪽 "그 밖"(바뀐 코드가 쓰는 것·함께 볼 곳·함께 바뀜).
 * 노드 = 파일(심볼은 개수로), 크기·진하기 = 먼저 볼 파일(ranked) 점수, 색 = 이유.
 * 위치는 열·저장소 묶음으로 정해지므로 ELK 없이 여기서 계산한다(겹치지 않음을 테스트로 지킨다).
 */

export type ImpactReason = "call" | "db" | "coupled" | "related";

/** 이유별 색 — 테마 토큰이라 다크·라이트를 따라간다. */
export const REASONS: Record<ImpactReason, { label: MessageKey; color: string }> = {
  call: { label: "code.igraph.reason.call", color: "var(--color-accent)" },
  db: { label: "code.igraph.reason.db", color: "var(--color-success)" },
  coupled: { label: "code.igraph.reason.coupled", color: "var(--color-warning)" },
  related: { label: "code.igraph.reason.related", color: "var(--color-text-muted)" },
};

export const OTHER = "other";
/** 파일이 이보다 많으면 열마다 위 PER_COLUMN 개만 보이고 "+k개"로 펼친다. */
export const GRAPH_LIMIT = 60;
export const PER_COLUMN = 12;

/**
 * 파일 상자 폭·열 간격. 보통 열은 바꾼 파일 · 깊이 1 · 깊이 2 · 그 밖 4개 — 3×240 + 200 = 920px 이
 * wide 본문(896px)의 캔버스에 읽히는 배율(0.86 이상)로 다 들어가게(QA-30). 긴 경로는 상자 title 로.
 */
export const NODE_W = 200;
export const COL_STEP = NODE_W + 40;
const HEADER_H = 30;
const REPO_H = 22;
const ROW_GAP = 8;
const GROUP_GAP = 14;
const MORE_H = 32;

export interface GraphFile {
  key: string;
  source: string;
  path: string;
  name: string;
  column: string; // "0" | "1" | … | OTHER
  reason: ImpactReason;
  seed: boolean;
  folded: boolean;
  score: number;
  weight: number; // 0..1 — 같은 결과 안에서 가장 높은 점수 대비
  symbols: string[];
  nodes: ImpactNode[];
  ranked?: RankedFile;
  coupled: Coupled[];
}

export interface GraphEdge {
  id: string;
  from: string;
  to: string;
  reason: ImpactReason;
  certainty: Certainty | "history";
  dashed: boolean;
}

export interface GraphColumn {
  key: string;
  label: string;
  total: number;
  files: GraphFile[]; // 보이는 것만, 저장소 묶음·점수순
  hidden: number;
  expanded: boolean;
}

export interface GraphModel {
  columns: GraphColumn[];
  edges: GraphEdge[];
  files: Map<string, GraphFile>;
  byId: Map<string, ImpactNode>;
  total: number;
  collapsible: boolean;
}

const fileKey = (source: string, path: string) => `${source}:${path}`;
const baseName = (p: string) => p.split("/").pop() ?? p;
const CERT_RANK: Record<string, number> = { static: 4, scip: 4, string_match: 2, file_import: 1, name_only: 1, related: 0, history: 0 };
const isSolid = (c: string) => c === "static" || c === "scip";

function reasonOf(n: ImpactNode, fallback: ImpactReason): ImpactReason {
  const kind = n.via?.kind;
  if (kind === "db" || kind === "db_shared") { return "db"; }
  return fallback;
}

const colOrder = (c: string) => (c === OTHER ? Number.MAX_SAFE_INTEGER : Number(c));

/** 결과의 모든 목록을 파일로 모은다 — 한 파일은 가장 왼쪽(얕은) 열에 한 번만. */
function collectFiles(graph: ImpactGraph): Map<string, GraphFile> {
  const files = new Map<string, GraphFile>();
  const put = (source: string, path: string, column: string, reason: ImpactReason, folded: boolean): GraphFile => {
    const key = fileKey(source, path);
    const old = files.get(key);
    if (!old) {
      const f: GraphFile = { key, source, path, name: baseName(path), column, reason, seed: column === "0", folded, score: 0, weight: 0, symbols: [], nodes: [], coupled: [] };
      files.set(key, f);
      return f;
    }
    if (colOrder(column) < colOrder(old.column)) {
      Object.assign(old, { column, reason, seed: column === "0" });
    } else if (column === old.column && old.reason === "db" && reason === "call") {
      old.reason = "call";
    }
    old.folded = old.folded && folded;
    return old;
  };
  const addNode = (n: ImpactNode, column: string, reason: ImpactReason, folded: boolean) => {
    const f = put(n.source, n.path, column, reasonOf(n, reason), folded);
    f.nodes.push(n);
    if (n.symbol && !f.symbols.includes(n.symbol)) { f.symbols.push(n.symbol); }
  };
  for (const n of graph.seeds) { addNode(n, "0", "call", false); }
  for (const n of graph.nodes) { addNode(n, String(Math.max(1, n.depth)), "call", false); }
  for (const n of moreOf(graph)) { addNode(n, String(Math.max(1, n.depth)), "call", true); }
  for (const n of graph.uses) { addNode(n, OTHER, "call", false); }
  for (const n of graph.related ?? []) { addNode(n, OTHER, "related", false); }
  for (const c of graph.coupled) { put(c.source, c.path, OTHER, "coupled", false).coupled.push(c); }
  return files;
}

/** 다른 작업이 넣는 graph.more(접어 둔 노드) — 없으면 빈 목록. */
function moreOf(graph: ImpactGraph): ImpactNode[] {
  return (graph as ImpactGraph & { more?: ImpactNode[] }).more ?? [];
}

function score(files: Map<string, GraphFile>, ranked: RankedFile[]) {
  const byKey = new Map(ranked.map((r) => [fileKey(r.source, r.path), r]));
  const floor = ranked.length > 0 ? Math.min(...ranked.map((r) => r.score)) : 1;
  let max = 0;
  for (const f of files.values()) {
    f.ranked = byKey.get(f.key);
    const nodeBest = Math.max(0, ...f.nodes.map((n) => n.score));
    const coupledBest = Math.max(0, ...f.coupled.map((c) => c.confidence * 0.5));
    // 순위 밖 파일은 걸은 점수(≤ 1)를 가장 낮은 순위 점수에 곱해 순위 파일 아래에 둔다.
    f.score = f.ranked?.score ?? floor * Math.max(nodeBest, coupledBest);
    if (!f.seed) { max = Math.max(max, f.score); }
  }
  for (const f of files.values()) {
    f.weight = f.seed ? 1 : max > 0 ? Math.min(1, f.score / max) : 0;
  }
}

function buildEdges(graph: ImpactGraph, files: Map<string, GraphFile>, byId: Map<string, ImpactNode>): GraphEdge[] {
  const edges = new Map<string, GraphEdge>();
  const link = (from: string, to: string, reason: ImpactReason, certainty: Certainty | "history") => {
    if (from === to || !files.has(from) || !files.has(to)) { return; }
    const id = `${from}->${to}`;
    const old = edges.get(id);
    if (old && CERT_RANK[old.certainty] >= CERT_RANK[certainty]) { return; }
    edges.set(id, { id, from, to, reason, certainty, dashed: !isSolid(certainty) });
  };
  for (const f of files.values()) {
    for (const n of f.nodes) {
      const parent = n.via ? byId.get(n.via.from) : undefined;
      if (n.via && parent) { link(fileKey(parent.source, parent.path), f.key, reasonOf(n, f.reason), n.via.certainty); }
    }
    for (const c of f.coupled) {
      const seed = graph.seeds.find((s) => s.path === c.with && s.source === c.source) ?? graph.seeds.find((s) => s.path === c.with);
      if (seed) { link(fileKey(seed.source, seed.path), f.key, "coupled", "history"); }
    }
  }
  return [...edges.values()];
}

const byScore = (a: GraphFile, b: GraphFile) => Number(a.folded) - Number(b.folded) || b.score - a.score || a.path.localeCompare(b.path);

/** 저장소별로 묶고(묶음은 가장 높은 점수순), 묶음 안은 점수순 — 흐린(접어 둔) 것은 뒤로. */
export function groupByRepo(list: GraphFile[]): GraphFile[] {
  const groups = new Map<string, GraphFile[]>();
  for (const f of [...list].sort(byScore)) {
    groups.set(f.source, [...(groups.get(f.source) ?? []), f]);
  }
  return [...groups.values()].flat();
}

const columnLabel = (key: string, tr: typeof t) => (key === "0" ? tr("code.igraph.seed") : key === OTHER ? tr("code.igraph.other") : tr("code.depth_n", { depth: key }));

/** 결과 → 열·엣지. expanded 는 "+k개"로 펼친 열 키. */
export function buildImpactGraph(graph: ImpactGraph, expanded: ReadonlySet<string> = new Set(), tr: typeof t = t): GraphModel {
  const byId = new Map<string, ImpactNode>();
  for (const n of [...graph.seeds, ...graph.nodes, ...moreOf(graph), ...graph.uses, ...(graph.related ?? [])]) {
    if (!byId.has(n.id)) { byId.set(n.id, n); }
  }
  const files = collectFiles(graph);
  score(files, graph.ranked ?? []);
  const total = files.size;
  const collapsible = total > GRAPH_LIMIT;
  const keys = [...new Set([...files.values()].map((f) => f.column))].sort((a, b) => colOrder(a) - colOrder(b));
  const columns = keys.map((key): GraphColumn => {
    const all = [...files.values()].filter((f) => f.column === key);
    const open = expanded.has(key);
    const keep = collapsible && !open ? [...all].sort(byScore).slice(0, PER_COLUMN) : all;
    return { key, label: columnLabel(key, tr), total: all.length, files: groupByRepo(keep), hidden: all.length - keep.length, expanded: open };
  });
  const visible = new Set(columns.flatMap((c) => c.files.map((f) => f.key)));
  const edges = buildEdges(graph, files, byId).filter((e) => visible.has(e.from) && visible.has(e.to));
  return { columns, edges, files, byId, total, collapsible };
}

export const nodeHeight = (f: GraphFile) => 50 + Math.round(16 * f.weight);

export interface LayoutItem {
  id: string;
  kind: "header" | "repo" | "file" | "more";
  column: string;
  x: number;
  y: number;
  h: number;
  file?: GraphFile;
  label?: string;
  /** more 칸: 열이 펼쳐져 있으면 true(누르면 접는다). */
  open?: boolean;
}

/** 열마다 위에서 아래로: 머리글 → (저장소 이름 → 파일들)… → "+k개". */
export function layoutImpactGraph(model: GraphModel, tr: typeof t = t): LayoutItem[] {
  const out: LayoutItem[] = [];
  model.columns.forEach((col, i) => {
    const x = i * COL_STEP;
    let y = 0;
    out.push({ id: `h:${col.key}`, kind: "header", column: col.key, x, y, h: HEADER_H, label: `${col.label} · ${col.total}` });
    y += HEADER_H + ROW_GAP;
    let repo = "";
    for (const f of col.files) {
      if (f.source !== repo) {
        if (repo) { y += GROUP_GAP; }
        repo = f.source;
        out.push({ id: `r:${col.key}:${repo}`, kind: "repo", column: col.key, x, y, h: REPO_H, label: repo });
        y += REPO_H + 4;
      }
      const h = nodeHeight(f);
      out.push({ id: f.key, kind: "file", column: col.key, x, y, h, file: f });
      y += h + ROW_GAP;
    }
    if (col.hidden > 0 || col.expanded) {
      out.push({ id: `m:${col.key}`, kind: "more", column: col.key, x, y: y + 4, h: MORE_H, label: col.hidden > 0 ? tr("code.igraph.more", { count: col.hidden }) : tr("code.overview.collapse"), open: col.hidden === 0 });
    }
  });
  return out;
}

/** 바꾼 파일에서 이 노드까지 거쳐 온 노드들(바꾼 쪽 → 이 노드). */
export function evidencePath(node: ImpactNode, byId: Map<string, ImpactNode>): ImpactNode[] {
  const chain: ImpactNode[] = [node];
  const seen = new Set([node.id]);
  let cur = node;
  while (cur.via) {
    const parent = byId.get(cur.via.from);
    if (!parent || seen.has(parent.id)) { break; }
    chain.unshift(parent);
    seen.add(parent.id);
    cur = parent;
  }
  return chain;
}

const shortName = (n: ImpactNode) => (n.symbol ? n.symbol.slice(n.symbol.indexOf("#") + 1) : baseName(n.path));

/** 마우스를 올렸을 때 보일 전체 경로: 바꾼 파일에서 이 파일까지(근거가 여럿이면 한 줄씩). */
export function hoverPath(f: GraphFile, byId: Map<string, ImpactNode>): string {
  const lines = [`${f.source} · ${f.path}`];
  for (const n of f.nodes.filter((x) => x.via).slice(0, 3)) {
    lines.push(evidencePath(n, byId).map((p) => `${baseName(p.path)}${p.symbol ? `#${shortName(p)}` : ""}`).join(" → "));
  }
  for (const c of f.coupled.slice(0, 2)) { lines.push(t("code.igraph.with", { with: baseName(c.with), count: c.support })); }
  return lines.join("\n");
}
