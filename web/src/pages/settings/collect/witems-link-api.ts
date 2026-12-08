import { useMutation, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import type { FullSyncConnection } from "./fullsync-api";

/** 단독판의 Witems 연결 한 곳(internal/http/witems_link.go) — Witems 앱에는 없다. */
export interface WitemsLinkStatus extends FullSyncConnection {
  /** [연결 끊기]로 끔(collector.json 은 남고 토큰만 지움) */
  disconnected?: boolean;
  planWorkspaces: number;
  hintDismissed: boolean;
}

/** 연결 상태가 바뀌면 작업 공간마다의 /publish/full·오늘 카드도 다시 읽는다. */
function useRefreshLink() {
  const client = useQueryClient();
  return () => client.invalidateQueries({ queryKey: ["workspaces"] });
}

/** [연결 끊기]: 맥의 수집기 연결(토큰)과 매일 올리기를 끈다. */
export function useDisconnectWitems() {
  const refresh = useRefreshLink();
  return useMutation({
    mutationFn: () => apiFetch<WitemsLinkStatus>("/witems-link/disconnect", { method: "POST", json: {} }),
    onSettled: refresh,
  });
}

/** 오늘의 `Witems 연결` 한 줄 안내 닫기(서버에 남아 다시 안 나옴). */
export function useDismissWitemsHint() {
  const refresh = useRefreshLink();
  return useMutation({
    mutationFn: () => apiFetch<WitemsLinkStatus>("/witems-link/hint", { method: "PUT", json: { dismissed: true } }),
    onSettled: refresh,
  });
}

/** 작업 공간을 매일 수집·올리기에서 뺀다/다시 넣는다(`맥이 이 작업 공간을 모음`). */
export function useSetCollectPaused(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (paused: boolean) => apiFetch<{ paused: boolean }>(`/workspaces/${encodeURIComponent(ws)}/collect/paused`, { method: "PUT", json: { paused } }),
    onSettled: () => client.invalidateQueries({ queryKey: ["workspaces", ws, "publish", "full"] }),
  });
}
