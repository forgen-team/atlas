import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { ApiError, apiFetch } from "@/src/shared/api/client";

/** 자동 점검 API — /v1/workspaces/{ws}/audit*. 모든 값은 [추정]. */
export type AuditState = "queued" | "running" | "done" | "failed";
export type AuditStatus = "ok" | "no_data" | "error";

export interface AuditMetric {
  key: string;
  label: string;
  definition: string;
  status: AuditStatus;
  value: number | null;
  num: number;
  den: number;
  display: string;
  condition: string;
  higherIsBetter: boolean;
  reason?: string;
  /** 판정판 — 판정 기준이 바뀐 지표만(없으면 첫 판). 판이 다른 회차끼리는 비교하지 않는다. */
  version?: number;
  extra?: Record<string, unknown>;
}

export interface AuditRun {
  id: string;
  state: AuditState;
  error?: string;
  trigger: "manual" | "daily";
  startedAt: string;
  finishedAt?: string;
  report?: { metrics: AuditMetric[]; timingsMs: Record<string, number> };
}

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}`;

export const auditKeys = {
  runs: (ws: string) => ["workspaces", ws, "audit", "runs"] as const,
  settings: (ws: string) => ["workspaces", ws, "audit", "settings"] as const,
};

const active = (r: AuditRun | undefined) => r?.state === "queued" || r?.state === "running";

/** 최근 30회(새것 먼저) — 도는 중이면 2초마다 다시 읽는다. */
export function useAuditRuns(ws: string) {
  return useQuery({
    queryKey: auditKeys.runs(ws),
    queryFn: async () => (await apiFetch<{ runs: AuditRun[] | null }>(`${base(ws)}/audit/runs?limit=30`)).runs ?? [],
    refetchInterval: (query) => (active(query.state.data?.[0]) ? 2000 : false),
  });
}

export function useStartAudit(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<AuditRun>(`${base(ws)}/audit`, { method: "POST" }),
    onSuccess: () => client.invalidateQueries({ queryKey: auditKeys.runs(ws) }),
  });
}

export function useAuditSettings(ws: string) {
  return useQuery({
    queryKey: auditKeys.settings(ws),
    queryFn: () => apiFetch<{ daily: boolean }>(`${base(ws)}/audit/settings`),
  });
}

export function useSaveAuditSettings(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (daily: boolean) => apiFetch<{ daily: boolean }>(`${base(ws)}/audit/settings`, { method: "PUT", json: { daily } }),
    onSuccess: (data) => client.setQueryData(auditKeys.settings(ws), data),
  });
}

/** 문항 초안 만들기 — 서버에 아직 없으면(404) unsupported 로 알린다. */
export type DraftResult = { jobId: string } | { unsupported: true };

export const DRAFT_SOURCES = ["issue", "doc", "slack_msg", "pr"] as const;
export const DRAFT_MAX = 40;

export function useEvalDraft(ws: string) {
  return useMutation({
    mutationFn: async (): Promise<DraftResult> => {
      try {
        return await apiFetch<{ jobId: string }>(`${base(ws)}/eval/draft`, { method: "POST", json: { from: DRAFT_SOURCES, max: DRAFT_MAX } });
      } catch (err) {
        if (err instanceof ApiError && (err.status === 404 || err.status === 405)) { return { unsupported: true }; }
        throw err;
      }
    },
  });
}
