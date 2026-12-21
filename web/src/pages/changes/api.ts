/** Shapes and calls of the change log (PLANS.md "변경 기록" API 계약): GET /workspaces/{ws}/changes, /workspaces/{ws}/changes/{id}. */
import { useQuery } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";

export interface ChangeSummary {
  id: string;
  sourceId: string;
  repo: string;
  branch: string;
  /** start = 이 저장소의 첫 기록(비교할 이전 기록 없음) */
  kind: "change" | "start";
  prevCommit: string;
  commit: string;
  committedAt: string;
  recordedAt: string;
  commitCount: number;
  added: number;
  removed: number;
  changed: number;
  affected: number;
  impactRunId: string;
  error: string;
}

export interface ChangeFeature { id: string; name: string }
export interface ChangedFeature extends ChangeFeature { files: string[] | null }
export interface ChangeCommit { sha: string; subject: string; author: string; at: string }

export interface Change extends ChangeSummary {
  commits: ChangeCommit[] | null;
  features: { added: ChangeFeature[] | null; removed: ChangeFeature[] | null; changed: ChangedFeature[] | null } | null;
}

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/changes`;

export const changeKeys = {
  list: (ws: string) => ["workspaces", ws, "changes"] as const,
  detail: (ws: string, id: string) => ["workspaces", ws, "changes", id] as const,
};

export const changeHref = (id: string) => `/changes/${encodeURIComponent(id)}`;

/** 최근 것 먼저(서버가 200개까지). */
export function useChanges(ws: string | null) {
  return useQuery({
    queryKey: changeKeys.list(ws ?? ""),
    queryFn: async () => (await apiFetch<{ items: ChangeSummary[] | null }>(base(ws ?? ""))).items ?? [],
    enabled: Boolean(ws),
  });
}

export function useChange(ws: string | null, id: string) {
  return useQuery({
    queryKey: changeKeys.detail(ws ?? "", id),
    queryFn: () => apiFetch<Change>(`${base(ws ?? "")}/${encodeURIComponent(id)}`),
    enabled: Boolean(ws && id),
  });
}
