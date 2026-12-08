import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import { apiBase } from "@/src/shared/config/runtime";

/** 골든 세트 판정 큐 — /v1/workspaces/{ws}/golden/* (internal/golden). 쓰기는 단독판만. */
export type GoldenKind = "policy" | "impact" | "answer";
export type GoldenVerdict = "confirmed" | "rejected" | "unsure";

export interface GoldenRef {
  source?: string;
  path?: string;
  line?: number;
  symbol?: string;
  candId?: string;
  seed?: string;
  rank?: number;
  runId?: string;
  itemId?: string;
}

export interface GoldenJudgment {
  kind: GoldenKind;
  key: string;
  ref: GoldenRef;
  verdict: GoldenVerdict;
  note: string;
  origin: "local" | "import";
  judgedAt: string;
}

export interface GoldenItem {
  kind: GoldenKind;
  key: string;
  ref: GoldenRef;
  title: string;
  lines: Array<{ label: string; text?: string; where?: string }>;
  judgment: GoldenJudgment | null;
}

export interface GoldenCount {
  kind?: GoldenKind;
  label?: string;
  confirmed: number;
  rejected: number;
  unsure: number;
  value: number | null;
}

export interface GoldenQueue {
  params: { seed: string; policy: number; impact: number; answer: number };
  items: GoldenItem[];
  progress: Array<{ kind: GoldenKind; label: string; sampled: number; judged: number; empty?: string }>;
  summary: { all: GoldenCount; kinds: GoldenCount[] };
}

export interface GoldenImportResult {
  added: number;
  skipped: number;
  failed: Array<{ index: number; key?: string; reason: string }>;
}

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/golden`;

export const goldenKeys = { queue: (ws: string) => ["workspaces", ws, "golden", "queue"] as const };

export function useGoldenQueue(ws: string, enabled = true) {
  return useQuery({ queryKey: goldenKeys.queue(ws), queryFn: () => apiFetch<GoldenQueue>(`${base(ws)}/queue`), enabled });
}

/** 판정·되돌리기 뒤에는 큐의 그 표본만 바꿔 끼운다(다시 뽑지 않아 순서가 그대로). */
function useReplaceJudgment(ws: string) {
  const client = useQueryClient();
  return (kind: GoldenKind, key: string, judgment: GoldenJudgment | null) => {
    client.setQueryData<GoldenQueue>(goldenKeys.queue(ws), (q) => q && ({
      ...q,
      items: q.items.map((it) => (it.kind === kind && it.key === key ? { ...it, judgment } : it)),
    }));
    void client.invalidateQueries({ queryKey: ["workspaces", ws, "audit"] });
  };
}

export function useJudge(ws: string) {
  const replace = useReplaceJudgment(ws);
  return useMutation({
    mutationFn: (body: { item: GoldenItem; verdict: GoldenVerdict; note: string }) =>
      apiFetch<GoldenJudgment>(`${base(ws)}/judgments`, {
        method: "PUT",
        json: { kind: body.item.kind, key: body.item.key, ref: body.item.ref, verdict: body.verdict, note: body.note },
      }),
    onSuccess: (j) => replace(j.kind, j.key, j),
  });
}

export function useUndoJudgment(ws: string) {
  const replace = useReplaceJudgment(ws);
  return useMutation({
    mutationFn: (item: GoldenItem) =>
      apiFetch<{ judgment: GoldenJudgment | null }>(`${base(ws)}/judgments/undo`, { method: "POST", json: { kind: item.kind, key: item.key } }),
    onSuccess: (res, item) => replace(item.kind, item.key, res.judgment),
  });
}

export function useImportJudgments(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (file: unknown) => apiFetch<GoldenImportResult>(`${base(ws)}/import`, { method: "POST", json: file }),
    onSuccess: () => client.invalidateQueries({ queryKey: goldenKeys.queue(ws) }),
  });
}

export function goldenExportUrl(ws: string): string {
  return `${apiBase()}${base(ws)}/export`;
}
