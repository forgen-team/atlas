import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";

/** GET|PUT /v1/workspaces/{ws}/noise (internal/http/noise.go, 설계 §12.1 노이즈 빼기). */
export type RepoRole = "code" | "doc" | "config";

export interface NoiseSettings {
  excludePaths: string[];
  /** 소스 id → 저장소 역할(정해 둔 것만; 없으면 파일 비율로 자동) */
  repoRoles: Record<string, RepoRole>;
}

export interface NoiseRepo {
  sourceId: string;
  source: string;
  role: RepoRole;
  auto: RepoRole;
  set: boolean;
  files: Record<string, number> | null;
}

export interface NoiseRule {
  role: string;
  noise: boolean;
  examples: string[];
}

export interface NoiseView {
  settings: NoiseSettings;
  repos: NoiseRepo[] | null;
  rules: NoiseRule[] | null;
}

const path = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/noise`;
export const noiseKey = (ws: string) => ["workspaces", ws, "noise"] as const;

export function useNoise(ws: string) {
  return useQuery({ queryKey: noiseKey(ws), queryFn: () => apiFetch<NoiseView>(path(ws)) });
}

/** 저장하면 지도·흐름·질문이 새 규칙으로 다시 읽힌다(모든 작업 공간 쿼리를 무효화). */
export function useSaveNoise(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (s: NoiseSettings) => apiFetch<NoiseView>(path(ws), { method: "PUT", json: s }),
    onSuccess: (v) => {
      client.setQueryData(noiseKey(ws), v);
      void client.invalidateQueries({ queryKey: ["workspaces", ws] });
      void client.invalidateQueries({ queryKey: ["flow", ws] });
    },
  });
}
