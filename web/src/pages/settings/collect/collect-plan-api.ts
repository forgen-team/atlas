import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import type { ExternalKind } from "@/src/shared/api/types";

/**
 * 수집 구성(Witems 만, 2026-11-27): 오너가 고르고 맥 수집기(`atlas collector`)가 받아 적용한다.
 * 화면은 /v1/collection(오너 세션), 맥은 /v1/collect/{inventory,targets,report}(맥 연결 토큰).
 */
export type PlanKind = Extract<ExternalKind, "jira-claude" | "confluence-claude" | "slack-claude" | "notion-claude" | "bitbucket-claude" | "github-gh">;
export const PLAN_KINDS: PlanKind[] = ["jira-claude", "confluence-claude", "slack-claude", "notion-claude", "bitbucket-claude", "github-gh"];

export interface PlanSource {
  kind: PlanKind;
  config: Record<string, unknown>;
}

export interface PlanApplied {
  at: string;
  created?: boolean;
  renamed?: boolean;
  added: number;
  enabled: number;
  disabled: number;
  updated: number;
  repos: number;
  sources: number;
  errors?: string[];
}

/** 맥의 전체 올리기 결과(fullsync.Last). */
export interface PlanUpload {
  at: string;
  ok: boolean;
  same?: boolean;
  size?: number;
  gzSize?: number;
  chunks?: number;
  seconds: number;
  error?: string;
}

export interface PlanRun {
  at: string;
  ok: boolean;
  collectSeconds: number;
  collectError?: string;
  upload?: PlanUpload;
  error?: string;
}

/** 지금 모으기 요청(맥이 5분마다 확인): requested(맥이 아직 안 봄) → received → collect → analyze → upload, 끝나면 사라진다. */
export interface CollectRequest {
  id: string;
  requestedAt: string;
  stage: "requested" | "received" | "collect" | "analyze" | "upload";
  stageAt?: string;
}

export interface PlanWorkspace {
  id: string;
  name: string;
  workspaceId?: string;
  /** 맥이 적용·수집하지 않음(데이터는 그대로) */
  paused?: boolean;
  repos: string[];
  /** 저장소 경로 → 기준 브랜치(변경 기록을 쌓는 브랜치). 없는 저장소는 변경 기록을 남기지 않는다 */
  repoBases?: Record<string, string>;
  sources: PlanSource[];
  createdAt: string;
  updatedAt: string;
  applied: PlanApplied | null;
  run: PlanRun | null;
  request?: CollectRequest | null;
}

export interface InventoryRepo {
  name: string;
  path: string;
  origin?: string;
  branch?: string;
  /** 이 저장소의 브랜치(원격은 origin/ 이 붙어 올 수 있다)와 기본 브랜치 */
  branches?: string[];
  defaultBranch?: string;
  lastCommitAt?: string;
}

export interface Inventory {
  at: string;
  roots: string[];
  repos: InventoryRepo[];
}

export interface CollectionState {
  workspaces: PlanWorkspace[];
  inventory: Inventory | null;
  report: { at: string; receivedAt: string; repos: number; error?: string } | null;
  /** 맥이 지금 모으기 요청을 마지막으로 확인한 때. recent = 15분 안(아니면 예전 수집기이거나 맥이 꺼짐). */
  requestCheck?: { at?: string; recent: boolean };
}

export interface PlanInput {
  name: string;
  repos: string[];
  repoBases: Record<string, string>;
  sources: PlanSource[];
}

const KEY = ["collection"] as const;

export const hasRequest = (state: CollectionState | undefined): boolean => (state?.workspaces ?? []).some((w) => w.request);

/** 지금 모으기 요청이 남아 있는 동안만 5초마다 다시 읽는다(맥이 단계를 알린다). */
export function useCollection(enabled = true) {
  return useQuery({
    queryKey: KEY,
    queryFn: () => apiFetch<CollectionState>("/collection"),
    enabled,
    refetchInterval: (query) => (hasRequest(query.state.data) ? 5000 : false),
  });
}

/** 지금 모으기(W): 작업 공간마다 요청을 남긴다(맥이 5분 안에 확인해 바로 모은다). 돌려주는 값 = 남긴 요청 수. */
export function useRequestCollectNow() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (ids: string[]) => {
      for (const id of ids) {
        await apiFetch<{ request: CollectRequest }>(`/collection/workspaces/${encodeURIComponent(id)}/collect-now`, { method: "POST" });
      }
      return ids.length;
    },
    onSettled: () => client.invalidateQueries({ queryKey: KEY }),
  });
}

export function useCreatePlanWorkspace() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (name: string) => apiFetch<PlanWorkspace>("/collection/workspaces", { method: "POST", json: { name } }),
    onSuccess: () => client.invalidateQueries({ queryKey: KEY }),
  });
}

/** 만든 구성에 저장소·외부 소스를 더해 저장한다. 같은 이름 사본이 있으면 서버가 그 소스를 이어받아 두고, 같은 종류는 고른 값이 이긴다. */
async function createWith(input: { name: string; repos: string[]; repoBases?: Record<string, string>; sources?: PlanSource[] }): Promise<PlanWorkspace> {
  const ws = await apiFetch<PlanWorkspace>("/collection/workspaces", { method: "POST", json: { name: input.name } });
  const picked = input.sources ?? [];
  const kinds = new Set(picked.map((s) => s.kind));
  const sources = [...ws.sources.filter((s) => !kinds.has(s.kind)), ...picked];
  const repos = [...new Set([...ws.repos, ...input.repos])].sort();
  return apiFetch<PlanWorkspace>(`/collection/workspaces/${encodeURIComponent(ws.id)}`, { method: "PUT", json: { name: ws.name, repos, repoBases: { ...ws.repoBases, ...input.repoBases }, sources } });
}

/** 이름·저장소(·외부 소스)로 한 번에 만든다(만들기 → 저장) — 설정 › 수집 › 새 작업 공간. */
export function useCreatePlanWorkspaceWithRepos() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: createWith,
    onSettled: () => client.invalidateQueries({ queryKey: KEY }),
  });
}

/** 구성에서 뺀 것을 되돌린다(토스트 [되돌리기]): 같은 이름·저장소·소스로 다시 만들고, 멈춰 있었으면 다시 멈춘다. 화면이 내려간 뒤에도 돈다. */
export async function restorePlanWorkspace(client: QueryClient, ws: PlanWorkspace): Promise<PlanWorkspace> {
  try {
    const made = await createWith({ name: ws.name, repos: ws.repos, repoBases: ws.repoBases, sources: ws.sources });
    if (!ws.paused) { return made; }
    return await apiFetch<PlanWorkspace>(`/collection/workspaces/${encodeURIComponent(made.id)}/paused`, { method: "PUT", json: { paused: true } });
  } finally {
    void client.invalidateQueries({ queryKey: KEY });
  }
}

export function useSavePlanWorkspace(id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: PlanInput) => apiFetch<PlanWorkspace>(`/collection/workspaces/${encodeURIComponent(id)}`, { method: "PUT", json: input }),
    onSuccess: () => client.invalidateQueries({ queryKey: KEY }),
  });
}

export function usePausePlanWorkspace(id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (paused: boolean) => apiFetch<PlanWorkspace>(`/collection/workspaces/${encodeURIComponent(id)}/paused`, { method: "PUT", json: { paused } }),
    onSuccess: () => client.invalidateQueries({ queryKey: KEY }),
  });
}

/** 구성에서 빼기: 구성 행만 지운다(맥·서버의 작업 공간 데이터는 남고, 맥은 더 돌리지 않는다). */
export function useRemovePlanWorkspace(id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<void>(`/collection/workspaces/${encodeURIComponent(id)}`, { method: "DELETE" }),
    onSuccess: () => client.invalidateQueries({ queryKey: KEY }),
  });
}
