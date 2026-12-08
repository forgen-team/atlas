import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch, errorFromText } from "@/src/shared/api/client";
import type { Grade } from "@/src/shared/api/knowledge";
import { apiBase } from "@/src/shared/config/runtime";

/** 영향 화면이 쓰는 API(S17) — /v1/workspaces/{ws}/impact*, 심볼 검색은 /symbols. */
export type InputKind = "symbols" | "diff" | "pr";
export type Certainty = "static" | "scip" | "string_match" | "file_import" | "name_only" | "related";
export type RunState = "queued" | "running" | "done" | "failed";

export interface ImpactInput {
  kind: InputKind;
  targets?: string[];
  symbolIds?: number[];
  fileIds?: number[];
  source?: string;
  base?: string;
  head?: string;
  pr?: number;
  depth?: number;
  noLlm?: boolean;
  prediction?: string;
}

export interface Via {
  from: string;
  kind: string;
  certainty: Certainty;
  line?: number;
  detail?: string;
  cross?: boolean;
}

export interface ImpactNode {
  id: string;
  fileId: number;
  symbolId?: number;
  source: string;
  path: string;
  symbol?: string;
  symbolKind?: string;
  line?: number;
  component?: string;
  depth: number;
  score: number;
  test?: boolean;
  via?: Via;
}

export interface Coupled {
  source: string;
  path: string;
  with: string;
  support: number;
  confidence: number;
  staticAlso: boolean;
  window: string;
}

export interface PolicyLink {
  cardId: string;
  title: string;
  status: string;
  grade: Grade;
  node: string;
  /** same_file: 바꾼 심볼이 아니라 같은 파일(다른 심볼·파일)에 묶인 카드. */
  method?: string;
}

export interface AskPerson {
  identityId: string;
  displayName: string;
  share: number;
  files: number;
  window: string;
  /** 영향 파일에 남긴 마지막 커밋 시각(전체 이력)·커밋 수(window 안) */
  lastAt?: string;
  commits?: number;
  /** 바꾸는 파일에 이력이 없어 그 묶음(컴포넌트)의 기록상 담당을 대신 보인다 — 기능 페이지의 "기록상 담당"과 같은 정의 */
  onRecord?: boolean;
}

/** 변경이 닿는 영역(다른 저장소·다른 묶음) 하나와 그 코드를 작업한 사람 */
export interface AreaPeople {
  area: string;
  source: string;
  files: number;
  people: AskPerson[];
}

/** CODEOWNERS 가 바꾸는 파일에 지정한 담당 */
export interface DeclaredOwner {
  owner: string;
  source: string;
  pattern: string;
  path: string;
}

export interface UnseenItem {
  kind: string;
  source: string;
  path: string;
  line?: number;
  note?: string;
  node: string;
}

export interface PredictionDiff {
  hits: Array<{ text: string; nodes: string[] }>;
  extra: string[];
  missed: string[];
}

export interface DiffFile {
  path: string;
  status: string;
  inIndex: boolean;
}

export interface GraphStats {
  seeds: number;
  nodes: number;
  folded?: number;
  files: number;
  sources: number;
  byDepth: Record<string, number>;
  byCertainty: Record<string, number>;
  components: string[];
  crossSources: number;
}

/** 먼저 볼 파일(점수순) — 이유: node·use·related:<규칙>·coupled. */
export interface RankedFile {
  source: string;
  sourceId: string;
  path: string;
  score: number;
  reasons: string[];
}

export interface ImpactGraph {
  seeds: ImpactNode[];
  nodes: ImpactNode[];
  /** 접어 둔 노드(공용 표·읽기만 하는 이웃·낮은 점수) — 버리지 않고 "더 보기"로. */
  more?: ImpactNode[];
  uses: ImpactNode[];
  related?: ImpactNode[];
  coupled: Coupled[];
  /** 노이즈로 뺀 파일(생성 파일·제외 경로·문서 저장소, 그리고 호출·의존 목록의 테스트) — 버리지 않고 "테스트·생성 파일 포함"으로 */
  hidden?: ImpactNode[];
  hiddenCoupled?: Coupled[];
  noiseIncluded?: boolean;
  ranked?: RankedFile[];
  policies: PolicyLink[];
  tests: { files: ImpactNode[]; untested: string[] };
  askPeople?: AskPerson[];
  changePeople?: AskPerson[];
  areaPeople?: AreaPeople[];
  declaredOwners?: DeclaredOwner[];
  unseen: { counts: Record<string, number>; items: UnseenItem[]; always: string[] };
  notes: string[];
  diff?: { source: string; base: string; head: string; files: DiffFile[]; pr?: { number: number; title: string; repo: string } };
  truncated: boolean;
  stats: GraphStats;
  prediction?: PredictionDiff;
}

export interface SummaryItem {
  text: string;
  nodes: string[];
  grade: Grade;
}

export interface ImpactSummary {
  status: "ok" | "disabled" | "consent_required" | "budget" | "unavailable" | "error";
  message?: string;
  items: SummaryItem[];
  removed: Array<{ text: string; reason: string }>;
}

export interface ImpactRun {
  id: string;
  input: ImpactInput;
  label: string;
  state: RunState;
  error?: string;
  /** 실패 코드: NO_EXTRACT(읽은 코드 없음) · BAD_INPUT · ANALYZE_FAILED */
  errorCode?: "NO_EXTRACT" | "BAD_INPUT" | "ANALYZE_FAILED";
  /** 화면에 보일 한 줄(해요체). error 는 내부 원문이라 보이지 않는다 */
  errorMessage?: string;
  createdAt: string;
  finishedAt?: string;
  graph?: ImpactGraph;
  summary?: ImpactSummary;
  stats?: GraphStats;
}

export interface SymbolHit {
  id: number;
  kind: string;
  name: string;
  symbolPath: string;
  file: { id: number; path: string; source: string };
}

export interface PRItem {
  repo: string;
  number: number;
  title: string;
  state: string;
  sourceBranch: string;
  destinationBranch: string;
}

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}`;

export const impactKeys = {
  runs: (ws: string) => ["workspaces", ws, "impact", "runs"] as const,
  run: (ws: string, id: string) => ["workspaces", ws, "impact", "run", id] as const,
  symbols: (ws: string, q: string) => ["workspaces", ws, "symbols", q] as const,
  branches: (ws: string, source: string) => ["workspaces", ws, "impact", "branches", source] as const,
  prs: (ws: string, q: string) => ["workspaces", ws, "impact", "prs", q] as const,
};

/**
 * 받은 결과의 목록을 빈 목록으로 채운다. 서버도 목록을 null 로 보내지 않지만(jsonx.EmptySlices),
 * 옛 서버·옛 저장 결과가 null 을 주면 화면이 `.length` 에서 통째로 멈췄다(oss-r1 M2). 화면들은 이 모양만 믿는다.
 */
export function normalizeRun(run: ImpactRun): ImpactRun {
  const g = run.graph;
  const summary = run.summary && { ...run.summary, items: run.summary.items ?? [], removed: run.summary.removed ?? [] };
  if (!g) return summary ? { ...run, summary } : run;
  const p = g.prediction;
  return {
    ...run,
    summary,
    graph: {
      ...g,
      seeds: g.seeds ?? [],
      nodes: g.nodes ?? [],
      more: g.more ?? [],
      uses: g.uses ?? [],
      related: g.related ?? [],
      coupled: g.coupled ?? [],
      hidden: g.hidden ?? [],
      hiddenCoupled: g.hiddenCoupled ?? [],
      ranked: g.ranked ?? [],
      policies: g.policies ?? [],
      tests: { files: g.tests?.files ?? [], untested: g.tests?.untested ?? [] },
      askPeople: g.askPeople ?? [],
      changePeople: g.changePeople ?? [],
      areaPeople: (g.areaPeople ?? []).map((a) => ({ ...a, people: a.people ?? [] })),
      declaredOwners: g.declaredOwners ?? [],
      unseen: { counts: g.unseen?.counts ?? {}, items: g.unseen?.items ?? [], always: g.unseen?.always ?? [] },
      notes: g.notes ?? [],
      stats: { ...g.stats, byDepth: g.stats?.byDepth ?? {}, byCertainty: g.stats?.byCertainty ?? {}, components: g.stats?.components ?? [] },
      diff: g.diff && { ...g.diff, files: g.diff.files ?? [] },
      prediction: p && { hits: (p.hits ?? []).map((h) => ({ ...h, nodes: h.nodes ?? [] })), extra: p.extra ?? [], missed: p.missed ?? [] },
    },
  };
}

const active = (state: RunState | undefined) => state === "queued" || state === "running";

export function useImpactRuns(ws: string | null) {
  return useQuery({
    queryKey: impactKeys.runs(ws ?? ""),
    queryFn: async () => (await apiFetch<{ runs: ImpactRun[] | null }>(`${wsPath(ws ?? "")}/impact/runs?limit=20`)).runs ?? [],
    enabled: Boolean(ws),
    refetchInterval: (query) => ((query.state.data ?? []).some((r) => active(r.state)) ? 2000 : false),
  });
}

/** 결과 하나 — 분석 중이면 1초마다 다시 읽는다(분석은 작업 큐에서 돈다). */
export function useImpactRun(ws: string | null, id: string | null) {
  return useQuery({
    queryKey: impactKeys.run(ws ?? "", id ?? ""),
    queryFn: async () => normalizeRun(await apiFetch<ImpactRun>(`${wsPath(ws ?? "")}/impact/runs/${encodeURIComponent(id ?? "")}`)),
    enabled: Boolean(ws && id),
    refetchInterval: (query) => (active(query.state.data?.state) ? 1000 : false),
  });
}

export function useStartImpact(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: ImpactInput) => apiFetch<ImpactRun>(`${wsPath(ws)}/impact`, { method: "POST", json: input }),
    onSuccess: () => client.invalidateQueries({ queryKey: impactKeys.runs(ws) }),
  });
}

export function useRerun(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => apiFetch<ImpactRun>(`${wsPath(ws)}/impact/runs/${encodeURIComponent(id)}/rerun`, { method: "POST" }),
    onSuccess: () => client.invalidateQueries({ queryKey: impactKeys.runs(ws) }),
  });
}

/** 결과 마크다운(GET …/export?format=md — 본문이 글). */
export async function fetchImpactMarkdown(ws: string, id: string): Promise<string> {
  const res = await fetch(`${apiBase()}${wsPath(ws)}/impact/runs/${encodeURIComponent(id)}/export?format=md`, { headers: { Accept: "text/markdown" } });
  const text = await res.text();
  if (!res.ok) { throw errorFromText(res.status, text); }
  return text;
}

export function useSymbolSearch(ws: string | null, q: string) {
  return useQuery({
    queryKey: impactKeys.symbols(ws ?? "", q),
    queryFn: async () => (await apiFetch<{ symbols: SymbolHit[] | null }>(`${wsPath(ws ?? "")}/symbols?q=${encodeURIComponent(q)}&limit=20`)).symbols ?? [],
    enabled: Boolean(ws) && q.trim().length >= 2,
  });
}

export function useBranches(ws: string | null, source: string) {
  return useQuery({
    queryKey: impactKeys.branches(ws ?? "", source),
    queryFn: async () => (await apiFetch<{ branches: string[] | null }>(`${wsPath(ws ?? "")}/impact/branches?source=${encodeURIComponent(source)}`)).branches ?? [],
    enabled: Boolean(ws && source),
  });
}

export function usePRs(ws: string | null, q: string) {
  return useQuery({
    queryKey: impactKeys.prs(ws ?? "", q),
    queryFn: async () => (await apiFetch<{ prs: PRItem[] | null }>(`${wsPath(ws ?? "")}/impact/prs?q=${encodeURIComponent(q)}&limit=20`)).prs ?? [],
    enabled: Boolean(ws),
  });
}
