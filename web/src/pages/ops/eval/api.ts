import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch, describeError, errorFromBody, errorFromText } from "@/src/shared/api/client";
import { apiBase } from "@/src/shared/config/runtime";
import type { Turn } from "@/src/pages/ask/api";

/** 평가 화면이 쓰는 API(S21) — /v1/workspaces/{ws}/eval/*. */
export type ItemType = "flow" | "policy" | "impact" | "history" | "owner" | "trap";
export type RunState = "queued" | "running" | "done" | "failed";
export type Correctness = "correct" | "partial" | "wrong" | "";
export type MetricStatus = "pass" | "fail" | "pending" | "na";

export interface EvalItem {
  id: string;
  type: ItemType;
  question: string;
  expected: string;
  refs: string[];
  answerable: boolean;
  change: string[];
  breaks: string[];
  note: string;
  createdAt?: string;
  updatedAt?: string;
}

export type EvalItemInput = Omit<EvalItem, "id" | "createdAt" | "updatedAt">;

export interface Distribution {
  type: ItemType;
  label: string;
  count: number;
  target: number;
}

export interface RunConfig {
  pilot: boolean;
  repeat: number;
  noLlm: boolean;
  provider: string;
  model: string;
  llm: boolean;
  snapshotGroup: string;
  itemIds: string[];
}

export interface EvalRun {
  id: string;
  config: RunConfig;
  state: RunState;
  error?: string;
  startedAt: string;
  finishedAt?: string;
  total: number;
  done: number;
  judged: number;
}

export interface Facts {
  mode: string;
  reason?: string;
  packItems: number;
  citations: number;
  citationsPassed: number;
  failed: string[] | null;
  claims: Array<{ grade: string; refs: string[] }> | null;
  autoUnknown: boolean;
  set: string[] | null;
  set2?: string[] | null;
  repeated: boolean;
  breaks: Array<{ expect: string; found: boolean; match?: string }> | null;
  impactNodes: number;
  impactError?: string;
}

export interface ClaimJudgment {
  index: number;
  correct: boolean;
}

export interface EvidenceJudgment {
  claim: number;
  ref: string;
  supports: boolean;
}

export interface Judgment {
  correctness: Correctness;
  usefulness: number;
  saidUnknown: boolean | null;
  claims: ClaimJudgment[];
  evidence: EvidenceJudgment[];
  note: string;
  judgedAt?: string;
}

export interface EvalResult {
  ord: number;
  item: EvalItem;
  turnId: string;
  turn2Id?: string;
  impactRunId?: string;
  facts: Facts;
  error?: string;
  judgment: Judgment | null;
  turn?: Turn;
  impactLabel?: string;
}

export interface RunDetail {
  run: EvalRun;
  results: EvalResult[];
}

export interface Metric {
  key: string;
  label: string;
  definition: string;
  target: string;
  value: number | null;
  num: number;
  den: number;
  display: string;
  status: MetricStatus;
  auto: boolean;
  estimated: boolean;
  note?: string;
}

export interface Metrics {
  metrics: Metric[];
  items: number;
  judged: number;
  pending: number;
  errors: number;
  verdict: MetricStatus;
}

export interface ImportResult {
  created: number;
  skipped: number;
}

export interface ImportLineError {
  line: number;
  error: string;
}

/** 가져오기 거부 — 줄마다 이유(아무것도 넣지 않음). */
export class ImportRejected extends Error {
  readonly lines: ImportLineError[];

  constructor(message: string, lines: ImportLineError[]) {
    super(message);
    this.name = "ImportRejected";
    this.lines = lines;
  }
}

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/eval`;

export const evalKeys = {
  items: (ws: string) => ["workspaces", ws, "eval", "items"] as const,
  runs: (ws: string) => ["workspaces", ws, "eval", "runs"] as const,
  run: (ws: string, id: string) => ["workspaces", ws, "eval", "run", id] as const,
  metrics: (ws: string, id: string) => ["workspaces", ws, "eval", "metrics", id] as const,
};

const active = (state: RunState | undefined) => state === "queued" || state === "running";

export function useEvalItems(ws: string) {
  return useQuery({
    queryKey: evalKeys.items(ws),
    queryFn: () => apiFetch<{ items: EvalItem[] | null; distribution: Distribution[] }>(`${wsPath(ws)}/items`),
  });
}

function useInvalidateItems(ws: string) {
  const client = useQueryClient();
  return () => client.invalidateQueries({ queryKey: evalKeys.items(ws) });
}

export function useSaveItem(ws: string) {
  const invalidate = useInvalidateItems(ws);
  return useMutation({
    mutationFn: ({ id, input }: { id?: string; input: EvalItemInput }) => id
      ? apiFetch<EvalItem>(`${wsPath(ws)}/items/${encodeURIComponent(id)}`, { method: "PUT", json: input })
      : apiFetch<EvalItem>(`${wsPath(ws)}/items`, { method: "POST", json: input }),
    onSuccess: invalidate,
  });
}

export function useDeleteItem(ws: string) {
  const invalidate = useInvalidateItems(ws);
  return useMutation({
    mutationFn: (id: string) => apiFetch<void>(`${wsPath(ws)}/items/${encodeURIComponent(id)}`, { method: "DELETE" }),
    onSuccess: invalidate,
  });
}

/** 파일 본문을 그대로 보낸다 — 형식은 서버가 첫 글자로 알아낸다. */
async function postImport(ws: string, text: string): Promise<ImportResult> {
  const res = await fetch(`${apiBase()}${wsPath(ws)}/items/import`, { method: "POST", headers: { Accept: "application/json" }, body: text });
  const body = (await res.json().catch((err: unknown) => {
    console.warn("atlas: import reply is not JSON", err);
    return {};
  })) as { error?: unknown; lines?: ImportLineError[] } & ImportResult;
  if (res.status === 400 && body.lines) { throw new ImportRejected(describeError(errorFromBody(res.status, body)), body.lines); }
  if (!res.ok) { throw errorFromBody(res.status, body); }
  return body;
}

export function useImportItems(ws: string) {
  const invalidate = useInvalidateItems(ws);
  return useMutation({ mutationFn: (text: string) => postImport(ws, text), onSuccess: invalidate });
}

export function exportUrl(ws: string, format: "json" | "csv"): string {
  return `${apiBase()}${wsPath(ws)}/items/export?format=${format}`;
}

export function useEvalRuns(ws: string) {
  return useQuery({
    queryKey: evalKeys.runs(ws),
    queryFn: async () => (await apiFetch<{ runs: EvalRun[] | null }>(`${wsPath(ws)}/runs?limit=20`)).runs ?? [],
    refetchInterval: (query) => ((query.state.data ?? []).some((r) => active(r.state)) ? 2000 : false),
  });
}

export function useStartRun(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (opts: { pilot: boolean; repeat: number; noLlm: boolean }) => apiFetch<EvalRun>(`${wsPath(ws)}/runs`, { method: "POST", json: opts }),
    onSuccess: () => client.invalidateQueries({ queryKey: evalKeys.runs(ws) }),
  });
}

/** 실행 하나 — 도는 중이면 1.5초마다 다시 읽는다(작업 큐에서 돈다). */
export function useRunDetail(ws: string, id: string) {
  return useQuery({
    queryKey: evalKeys.run(ws, id),
    queryFn: () => apiFetch<RunDetail>(`${wsPath(ws)}/runs/${encodeURIComponent(id)}`),
    refetchInterval: (query) => (active(query.state.data?.run.state) ? 1500 : false),
  });
}

export function useRunMetrics(ws: string, id: string, enabled: boolean) {
  return useQuery({
    queryKey: evalKeys.metrics(ws, id),
    queryFn: () => apiFetch<{ run: EvalRun; metrics: Metrics }>(`${wsPath(ws)}/runs/${encodeURIComponent(id)}/metrics`),
    enabled,
  });
}

export function useSaveJudgment(ws: string, runId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ itemId, judgment }: { itemId: string; judgment: Judgment }) =>
      apiFetch<Judgment>(`${wsPath(ws)}/runs/${encodeURIComponent(runId)}/items/${encodeURIComponent(itemId)}/judgment`, { method: "PUT", json: judgment }),
    onSuccess: () => Promise.all([
      client.invalidateQueries({ queryKey: evalKeys.run(ws, runId) }),
      client.invalidateQueries({ queryKey: evalKeys.metrics(ws, runId) }),
      client.invalidateQueries({ queryKey: evalKeys.runs(ws) }),
    ]),
  });
}

export async function fetchReport(ws: string, id: string): Promise<string> {
  const res = await fetch(`${apiBase()}${wsPath(ws)}/runs/${encodeURIComponent(id)}/report?format=md`, { headers: { Accept: "text/markdown" } });
  const text = await res.text();
  if (!res.ok) { throw errorFromText(res.status, text); }
  return text;
}
