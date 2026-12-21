/** 구조 지도 API(internal/flow/structure.go): GET /workspaces/{ws}/flow/structure, PUT …/flow/structure/users. */
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";

export type BoxKind = "user" | "fe" | "be" | "lib" | "other" | "db" | "ext";
export type LineKind = "http" | "db" | "event" | "import" | "use";

export interface BoxItem { label: string; sub?: string; count: number; trace?: string }

export interface Box {
  id: string;
  kind: BoxKind;
  name: string;
  sourceId: string;
  source: string;
  files: number;
  routes: number;
  called: number;
  tables: number;
  owners: string[] | null;
  items: BoxItem[] | null;
  more: number;
}

export interface Line {
  id: string;
  from: string;
  to: string;
  kind: LineKind;
  count: number;
  distinct: number;
  reads?: number;
  writes?: number;
}

export interface UserType {
  id: string;
  name: string;
  apps: string[];
  off: boolean;
  auto: boolean;
  edited: boolean;
  guessName?: string;
  guessApps?: string[];
  evidence: string[];
}

export interface Structure { nodes: Box[]; edges: Line[]; users: UserType[] }

/** 사람이 고친 것: 추정한 유형의 id 와 바꾼 값, 또는 새로 더한 것(added). */
export interface UserEdit { id: string; name?: string; apps?: string[]; off?: boolean; added?: boolean }

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/flow/structure`;
export const structureKey = (ws: string) => ["workspaces", ws, "structure"] as const;

export function useStructure(ws: string | null) {
  return useQuery({
    queryKey: structureKey(ws ?? ""),
    queryFn: async () => {
      const body = await apiFetch<Partial<Structure>>(base(ws ?? ""));
      return { nodes: body.nodes ?? [], edges: body.edges ?? [], users: body.users ?? [] } satisfies Structure;
    },
    enabled: Boolean(ws),
    staleTime: 5 * 60_000,
  });
}

export function useSaveUsers(ws: string) {
  const qc = useQueryClient();
  return useMutation({
    mutationFn: (users: UserEdit[]) => apiFetch<{ users: UserType[] }>(`${base(ws)}/users`, { method: "PUT", json: { users } }),
    onSuccess: () => qc.invalidateQueries({ queryKey: structureKey(ws) }),
  });
}
