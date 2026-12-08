import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";

/**
 * 맥 → Witems 전체 동기화(설계 §12.1) — /v1/workspaces/{ws}/publish/full. 주소·맥 연결 토큰은
 * collector.json(`atlas collector --setup`)에 있고 이 API 로는 오가지 않는다.
 */
export interface FullSyncConnection {
  configured: boolean;
  target?: string;
  /** 하루 한 번 launchd 작업(`atlas collector --install-agent`)이 깔려 있음 */
  agent: boolean;
  error?: string;
}

export interface FullSyncRun {
  state: "preparing" | "sending" | "verifying" | "done" | "failed";
  progress: { phase: string; sent: number; chunks: number };
  startedAt: string;
  error?: string;
}

export interface FullSyncLast {
  at: string;
  ok: boolean;
  trigger: string;
  error?: string;
  same?: boolean;
  size?: number;
  gzSize?: number;
  sent?: number;
  resumed?: number;
  chunks?: number;
  seconds: number;
}

export interface FullSyncState {
  connection: FullSyncConnection;
  run: FullSyncRun | null;
  last: FullSyncLast | null;
  /** `atlas collector` 가 Witems 수집 구성을 이 작업 공간에 마지막으로 적용한 때("" = 구성을 따르지 않음) */
  planAppliedAt?: string;
  /** 매일 수집·올리기에서 뺌(설정 › 수집 › 작업 공간 `맥이 이 작업 공간을 모음` 끔) */
  paused?: boolean;
}

const path = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/publish/full`;
const key = (ws: string) => ["workspaces", ws, "publish", "full"] as const;
const running = (r: FullSyncRun | null | undefined) => Boolean(r && r.state !== "done" && r.state !== "failed");

/** ws 가 없으면 읽지 않는다(작업 공간이 아직 없을 때). */
export function useFullSync(ws: string | null) {
  return useQuery({
    queryKey: key(ws ?? ""),
    queryFn: () => apiFetch<FullSyncState>(path(ws ?? "")),
    enabled: Boolean(ws),
    refetchInterval: (q) => (running(q.state.data?.run) ? 1000 : false),
  });
}

export function useStartFullSync(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<FullSyncRun>(path(ws), { method: "POST", json: {} }),
    onSuccess: () => client.invalidateQueries({ queryKey: key(ws) }),
  });
}

/** 여러 작업 공간을 한 번에 올린다(설정 › 수집 페이지 동작 `Witems 로 올리기`). */
export function useStartFullSyncMany() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (ids: string[]) => Promise.all(ids.map((ws) => apiFetch<FullSyncRun>(path(ws), { method: "POST", json: {} }))),
    onSettled: (_data, _err, ids) => Promise.all(ids.map((ws) => client.invalidateQueries({ queryKey: key(ws) }))),
  });
}

export { running as isRunning };
