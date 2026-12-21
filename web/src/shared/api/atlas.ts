import { useEffect, useRef } from "react";
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "./client";
import type { ExternalSourceInput, Job, Source, SourceScope, Workspace } from "./types";

export const queryKeys = {
  workspaces: ["workspaces"] as const,
  sources: (ws: string) => ["workspaces", ws, "sources"] as const,
  jobs: (ws: string) => ["workspaces", ws, "jobs"] as const,
};

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}`;

export function useWorkspaces() {
  return useQuery({
    queryKey: queryKeys.workspaces,
    queryFn: async () => (await apiFetch<{ workspaces: Workspace[] | null }>("/workspaces")).workspaces ?? [],
  });
}

export function useCreateWorkspace() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => apiFetch<Workspace>("/workspaces", { method: "POST", json: { name } }),
    onSuccess: () => client.invalidateQueries({ queryKey: queryKeys.workspaces }),
  });
}

export function useSources(ws: string | null) {
  return useQuery({
    queryKey: queryKeys.sources(ws ?? ""),
    queryFn: async () => (await apiFetch<{ sources: Source[] | null }>(`${wsPath(ws ?? "")}/sources`)).sources ?? [],
    enabled: Boolean(ws),
  });
}

/** 진행 중(queued·running) 작업이 있으면 2초마다 다시 읽는다. */
export function hasActiveJobs(jobs: readonly Job[] | undefined): boolean {
  return (jobs ?? []).some((job) => job.state === "queued" || job.state === "running");
}

export function useJobs(ws: string | null) {
  return useQuery({
    queryKey: queryKeys.jobs(ws ?? ""),
    queryFn: async () => (await apiFetch<{ jobs: Job[] | null }>(`${wsPath(ws ?? "")}/jobs`)).jobs ?? [],
    enabled: Boolean(ws),
    refetchInterval: (query) => (hasActiveJobs(query.state.data) ? 2000 : false),
  });
}

/** 소스·작업을 바꾼 뒤 둘 다 새로 읽는다. */
function useRefreshWorkspace(ws: string) {
  const client = useQueryClient();
  return () => Promise.all([
    client.invalidateQueries({ queryKey: queryKeys.sources(ws) }),
    client.invalidateQueries({ queryKey: queryKeys.jobs(ws) }),
  ]);
}

export function useAddGitSource(ws: string) {
  const refresh = useRefreshWorkspace(ws);
  return useMutation({
    mutationFn: (path: string) => apiFetch<Source>(`${wsPath(ws)}/sources`, { method: "POST", json: { kind: "git", path } }),
    onSuccess: refresh,
  });
}

export function useAddExternalSource(ws: string) {
  const refresh = useRefreshWorkspace(ws);
  return useMutation({
    mutationFn: (input: ExternalSourceInput) => apiFetch<Source>(`${wsPath(ws)}/sources/ext`, { method: "POST", json: input }),
    onSuccess: refresh,
  });
}

export function useTestSource(ws: string) {
  return useMutation({
    mutationFn: (id: string) => apiFetch<SourceScope>(`${wsPath(ws)}/sources/${encodeURIComponent(id)}/test`, { method: "POST" }),
  });
}

/** 맥 화면의 기준 브랜치 고르기: 그 저장소 폴더의 브랜치(origin/ 을 뗀 이름)·기본 브랜치·지금 기준. */
export interface SourceBranches { branches: string[]; default: string; base: string }

export function useSourceBranches(ws: string, id: string | null) {
  return useQuery({
    queryKey: [...queryKeys.sources(ws), id ?? "", "branches"] as const,
    queryFn: () => apiFetch<SourceBranches>(`${wsPath(ws)}/sources/${encodeURIComponent(id ?? "")}/branches`),
    enabled: Boolean(ws && id),
  });
}

/** 저장소의 기준 브랜치 저장("" = 지정 안 함: 변경 기록을 남기지 않는다). */
export function useSetSourceBase(ws: string) {
  const refresh = useRefreshWorkspace(ws);
  return useMutation({
    mutationFn: ({ id, base }: { id: string; base: string }) =>
      apiFetch<{ base: string }>(`${wsPath(ws)}/sources/${encodeURIComponent(id)}/base`, { method: "PUT", json: { base } }),
    onSuccess: refresh,
  });
}

export function usePullSource(ws: string) {
  const refresh = useRefreshWorkspace(ws);
  return useMutation({
    mutationFn: (id: string) => apiFetch<unknown>(`${wsPath(ws)}/sources/${encodeURIComponent(id)}/pull`, { method: "POST" }),
    onSuccess: refresh,
  });
}

/** 지금 모으기(단독판) 한 번: 단계 collect → analyze → (맥 연결이면) upload → done | failed. */
export interface CollectNowRun {
  state: "collect" | "analyze" | "upload" | "done" | "failed";
  upload: boolean;
  startedAt: string;
  endedAt?: string;
  error?: string;
}

export const isCollecting = (run: CollectNowRun | null | undefined): boolean => Boolean(run && run.state !== "done" && run.state !== "failed");

const collectNowKey = (ws: string) => ["workspaces", ws, "collect-now"] as const;

/**
 * 지금 모으기 진행: 도는 동안만 2초마다 다시 읽는다.
 * 단계가 바뀔 때마다(수집 → 분석 → 끝) 소스·작업도 다시 읽는다 — 시작 직후 한 번만 읽으면 첫 수집이 끝나도
 * 저장소 줄이 "아직 수집 안 함"으로 남았다(oss-r5 U7).
 */
export function useCollectNowRun(ws: string | null) {
  const client = useQueryClient();
  const query = useQuery({
    queryKey: collectNowKey(ws ?? ""),
    queryFn: async () => (await apiFetch<{ run: CollectNowRun | null }>(`${wsPath(ws ?? "")}/collect/now`)).run,
    enabled: Boolean(ws),
    refetchInterval: (q) => (isCollecting(q.state.data) ? 2000 : false),
  });
  const stage = query.data ? `${query.data.startedAt}:${query.data.state}` : null;
  const seen = useRef<string | null | undefined>(undefined);
  useEffect(() => {
    const before = seen.current;
    seen.current = stage;
    // 처음 읽은 값(화면을 연 순간)은 이미 최신이다. 그 뒤 단계가 달라졌을 때만 다시 읽는다.
    if (!ws || before === undefined || before === stage) { return; }
    void client.invalidateQueries({ queryKey: queryKeys.sources(ws) });
    void client.invalidateQueries({ queryKey: queryKeys.jobs(ws) });
  }, [client, ws, stage]);
  return query;
}

/** 여러 작업 공간을 지금 모은다(수집 → 분석 → 연결돼 있으면 올리기). 돌려주는 값 = 시작한 작업 공간 수(이미 도는 것은 빼고). */
export function useCollectNow() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (ids: string[]) => {
      const results = await Promise.allSettled(ids.map((ws) => apiFetch<{ run: CollectNowRun }>(`${wsPath(ws)}/collect/now`, { method: "POST" })));
      const started = results.filter((r) => r.status === "fulfilled").length;
      const failed = results.find((r): r is PromiseRejectedResult => r.status === "rejected");
      if (started === 0 && failed) { throw failed.reason; }
      return started;
    },
    onSettled: (_data, _err, ids) => Promise.all(ids.flatMap((ws) => [
      client.invalidateQueries({ queryKey: collectNowKey(ws) }),
      client.invalidateQueries({ queryKey: queryKeys.sources(ws) }),
      client.invalidateQueries({ queryKey: queryKeys.jobs(ws) }),
    ])),
  });
}

/** 새 작업 공간(단독판): 이름으로 만들고 git 폴더를 차례로 등록한다. 폴더 하나가 실패하면 거기서 멈추고 오류를 돌려준다(만든 작업 공간은 남음). */
export function useCreateWorkspaceWithFolders() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async ({ name, folders }: { name: string; folders: string[] }) => {
      const ws = await apiFetch<Workspace>("/workspaces", { method: "POST", json: { name } });
      for (const path of folders) {
        await apiFetch<Source>(`${wsPath(ws.id)}/sources`, { method: "POST", json: { kind: "git", path } });
      }
      return ws;
    },
    onSettled: () => client.invalidateQueries({ queryKey: queryKeys.workspaces }),
  });
}
