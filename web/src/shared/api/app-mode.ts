import { useQuery } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";

/** GET /v1/mode — Witems 앱이면 수집 대신 "단독판에서 보내기"(설계 §12 D6). */
export interface AppMode {
  mode: "standalone" | "witems";
  readOnly?: boolean;
  /** `atlas publish --to` 에 넣을 주소(Witems 만) */
  publishTo?: string;
  /** 맥이 작업 공간 전체를 올릴 수 있는 서버(`atlas publish --full`) */
  fullSync?: boolean;
}

/** 받은 전체 사본(GET /v1/import/full, Witems 만). */
export interface FullCopy {
  workspaceId: string;
  workspace: string;
  sha256: string;
  size: number;
  receivedAt: string;
}

/** 지난번에 받은 묶음(GET /v1/import, Witems 만). */
export interface ImportInfo {
  workspaceId: string;
  workspace: string;
  last: { publishId: string; at: string; parts: number; received: number; cards: number };
}

export function useAppMode() {
  return useQuery({ queryKey: ["mode"], queryFn: () => apiFetch<AppMode>("/mode"), staleTime: Infinity });
}

/** 모드를 못 읽으면(구버전 서버·오류) 단독판으로 본다 — Witems 서버는 막힌 동작을 403 으로 거절한다. */
export function useIsWitemsMode(): boolean {
  const mode = useAppMode().data?.mode;
  return __WITEMS__ && mode === "witems";
}

export function useImports(enabled: boolean) {
  return useQuery({
    queryKey: ["imports"],
    queryFn: async () => (await apiFetch<{ imports: ImportInfo[] | null }>("/import")).imports ?? [],
    enabled: __WITEMS__ && enabled,
  });
}

export function useFullCopies(enabled: boolean) {
  return useQuery({
    queryKey: ["imports", "full"],
    queryFn: async () => (await apiFetch<{ copies: FullCopy[] | null }>("/import/full")).copies ?? [],
    enabled: __WITEMS__ && enabled,
  });
}
