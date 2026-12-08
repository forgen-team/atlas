import { keepPreviousData, useQuery } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import { useIncludeNoise, withNoise } from "@/src/shared/lib/noise";

/** Response shapes of internal/http/flow.go (internal/flow system.go · area.go · trace.go). */
export interface AreaRef {
  id: string;
  name: string;
  confirmed: boolean;
  components: number;
  files: number;
}

export interface FlowItem {
  label: string;
  sub?: string;
  count: number;
  trace?: string;
}

export type SysKind = "fe" | "be" | "lib" | "other" | "db";

export interface SysNode {
  id: string;
  kind: SysKind;
  name: string;
  sourceId: string;
  source: string;
  files: number;
  routes: number;
  called: number;
  tables: number;
  owners: string[];
  policies: number;
  /** policies 중 사람이 확인한 것(나머지는 확인 전 후보) */
  policiesConfirmed?: number;
  component?: string;
  items: FlowItem[];
  more: number;
  areas: AreaRef[];
  moreAreas: number;
}

export interface SysEdge {
  id: string;
  from: string;
  to: string;
  kind: "http" | "db" | "import";
  count: number;
  distinct: number;
  reads?: number;
  writes?: number;
  /** op 없는 표 사용(읽기·쓰기를 구분 못 함) */
  unknown?: number;
  /** http: 경로 문자열만 맞은 연결(호출 쪽 주소·파일·함수 이름이 대상 저장소를 가리키지 않음) */
  unnamed?: number;
}

export interface SystemFlow {
  nodes: SysNode[];
  edges: SysEdge[];
  areas: AreaRef[];
  totals: { sources: number; files: number; routes: number; tables: number; http: number; db: number; hiddenFiles?: number; hiddenSources?: number };
}

export type StageKey = "screen" | "client" | "route" | "handler" | "table";

export interface StageItem {
  id: string;
  label: string;
  sub?: string;
  source: string;
  inArea: boolean;
  policies: number;
  count: number;
  byName?: boolean;
  trace?: string;
  component?: string;
  impact?: string;
}

export interface Stage {
  key: StageKey;
  label: string;
  total: number;
  items: StageItem[];
  more: number;
  policies: number;
  owners: string[];
}

export interface AreaFlow {
  area: AreaRef;
  stages: Stage[];
  edges: Array<{ from: string; to: string; count: number }>;
  policies: number;
  policiesConfirmed?: number;
  owners: string[];
}

export type StepKind = "screen" | "file" | "function" | "http" | "route" | "handler" | "table";

export interface Step {
  id: string;
  parent?: string;
  ref: string;
  level: number;
  kind: StepKind;
  label: string;
  sub?: string;
  source: string;
  op?: string;
  policies: number;
  byName?: boolean;
  repeat?: boolean;
  /** 깊이 한도에서 멈췄지만 사슬이 더 이어지는 곳 */
  cut?: boolean;
  trace?: string;
  component?: string;
  impact?: string;
}

export interface Trace {
  kind: "file" | "route";
  key: string;
  depth: number;
  steps: Step[];
  callers: Step[];
  moreCallers: number;
  truncated: boolean;
}

export interface Hit {
  kind: "file" | "route";
  key: string;
  label: string;
  sub: string;
  source: string;
  count: number;
  /** 화면 파일(사용자 여정이 시작하는 곳) */
  screen?: boolean;
}

/** 따라가기 시작점: "file=<저장소>:<경로>" 또는 "route=<저장소>:<METHOD> <경로>". */
export interface TraceStart {
  kind: "file" | "route";
  key: string;
}

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/flow`;

/** 키 끝의 noise 는 "테스트·생성 파일 포함"(shared/lib/noise) — 켜고 끈 결과를 따로 담는다. */
export const flowKeys = {
  all: (ws: string) => ["flow", ws] as const,
  system: (ws: string, noise = false) => ["flow", ws, "system", noise] as const,
  area: (ws: string, id: string, noise = false) => ["flow", ws, "area", id, noise] as const,
  trace: (ws: string, start: TraceStart, depth: number, noise = false) => ["flow", ws, "trace", start.kind, start.key, depth, noise] as const,
  search: (ws: string, q: string, noise = false) => ["flow", ws, "search", q, noise] as const,
};

export function useSystemFlow(ws: string) {
  const noise = useIncludeNoise();
  return useQuery({ queryKey: flowKeys.system(ws, noise), queryFn: () => apiFetch<SystemFlow>(withNoise(`${wsPath(ws)}/system`, noise)) });
}

export function useAreaFlow(ws: string, id: string) {
  const noise = useIncludeNoise();
  return useQuery({
    queryKey: flowKeys.area(ws, id, noise),
    queryFn: () => apiFetch<AreaFlow>(withNoise(`${wsPath(ws)}/areas/${encodeURIComponent(id)}`, noise)),
    enabled: id !== "",
  });
}

export function useTrace(ws: string, start: TraceStart | null, depth: number) {
  const noise = useIncludeNoise();
  return useQuery({
    queryKey: flowKeys.trace(ws, start ?? { kind: "file", key: "" }, depth, noise),
    queryFn: () => apiFetch<Trace>(withNoise(`${wsPath(ws)}/trace?${new URLSearchParams({ [start?.kind ?? "file"]: start?.key ?? "", depth: String(depth) })}`, noise)),
    enabled: start !== null,
  });
}

export function useFlowSearch(ws: string, q: string) {
  const noise = useIncludeNoise();
  return useQuery({
    queryKey: flowKeys.search(ws, q, noise),
    queryFn: async () => (await apiFetch<{ hits: Hit[] | null }>(withNoise(`${wsPath(ws)}/search?q=${encodeURIComponent(q)}`, noise))).hits ?? [],
    placeholderData: keepPreviousData,
  });
}
