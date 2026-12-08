import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";

/** 맥 연결 토큰의 상태(토큰 값은 없음) — GET /v1/collector-token (Witems 만, 오너 세션). */
export interface CollectorToken {
  id: string;
  createdAt: string;
  lastUsedAt: string | null;
}

const key = ["collector-token"] as const;

export function useCollectorToken() {
  return useQuery({
    queryKey: key,
    queryFn: async () => (await apiFetch<{ collector: CollectorToken | null }>("/collector-token")).collector,
  });
}

/** 새로 만들면 이전 토큰은 바로 폐기된다. 토큰은 이 응답에서 한 번만 온다. */
export function useCreateCollectorToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<{ token: string; collector: CollectorToken }>("/collector-token", { method: "POST" }),
    onSuccess: () => client.invalidateQueries({ queryKey: key }),
  });
}

export function useRevokeCollectorToken() {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<void>("/collector-token", { method: "DELETE" }),
    onSuccess: () => client.invalidateQueries({ queryKey: key }),
  });
}
