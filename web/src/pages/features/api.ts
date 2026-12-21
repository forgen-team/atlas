/** Shapes and calls of internal/http/features.go (재설계 시안 v2 — 업무 기능 목록 → 기능 페이지). */
import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import type { PackFlow } from "@/src/pages/ask/api";

export interface FeatureRoute { key: string; label: string; target: string; callers: number }
export interface FeatureJourney { id: string; name: string; screen?: string; named?: boolean; group?: string; actions?: string[] | null; file: string; routes: string[] }
export interface FeatureTable { name: string; source: string; write: boolean }

export interface Feature {
  id: string;
  /** 업무 이름(주문) — nameBy: ai = 모델이 근거로 지은 이름, table = 표 이름, screen = 화면 말, path = API 경로 낱말을 풀어 쓴 것, "" = 코드 낱말 */
  name: string;
  named: boolean;
  nameBy: "ai" | "table" | "screen" | "path" | "";
  /** 무슨 일을 하는지 한 줄(모델) */
  line?: string;
  words: string[] | null;
  /** API 경로의 다른 낱말과 같은 뜻의 말(Register, Sign up) — 찾기에만 쓴다 */
  aliases?: string[] | null;
  /** 사람이 찾을 다른 말: 파일 낱말과 묻기와 같은 사전의 말(회원가입, payment) — 찾기에만 쓴다 */
  terms?: string[] | null;
  areaId?: string;
  areaName?: string;
  main: string;
  routes: FeatureRoute[];
  journeys: FeatureJourney[] | null;
  sources: string[];
  files: string[];
  tables: FeatureTable[] | null;
  cards: string[] | null;
  owners: string[] | null;
  /** window 기간 안 이 기능 파일을 고친 커밋 수 */
  changes: number;
  /** changes·people 의 기준 기간("90d") — 영향 결과의 "신경 쓸 사람"이 먼저 보는 기간과 같다 */
  window: string;
  /** 바꾸면 챙길 사람: window 안 이 기능 파일에 커밋한 사람(commits>0), 없으면 기록상 담당(commits 0) */
  people: FeaturePerson[] | null;
  /** 주 API 사슬이 닿는 표(쓰는 것 먼저) — 흐름도와 같은 사슬 */
  mainTables: FeatureTable[] | null;
}

export interface FeaturePerson { name: string; commits: number }

/** 주의할 규칙: 같은 문장으로 읽히는 규칙 카드를 합친 것 — where 는 검사하는 함수, tested 는 근거에 테스트가 있음. */
export interface FeatureRule { id: string; text: string; readable: boolean; status: string; cards?: string[] | null; where?: CheckPlace[] | null; tested?: boolean }
/** 규칙을 검사하는 함수: name = 그 API 를 부르는 화면의 업무 이름(없으면 ""), code = 함수 이름(펼친 곳에만). */
export interface CheckPlace { name: string; file: string; code: string }

/** 이걸 바꾸면 영향(internal/flow FeatureImpact): 쓰는 데이터 · 부르는 화면 · 같은 데이터를 쓰는 기능. */
export interface DataUse { table: string; source: string; read: boolean; write: boolean; reads: string[] | null; writes: string[] | null; readAll?: boolean; writeAll?: boolean }
/** name = 업무 이름(없으면 "" — 파일 이름을 작게), code = 함수 이름(펼친 경로에만). */
export interface ImpactScreen { name: string; file: string; code?: string; api: string }
export interface ImpactLink { id: string; name: string; op: "write" | "read"; table: string; columns: string[] | null; screen?: string; api: string }
export interface FeatureImpact { data: DataUse[] | null; screens: ImpactScreen[] | null; direct: ImpactLink[] | null; readers: ImpactLink[] | null }

/** 업무 묶음(internal/flow FeatureGroup): 일 순서대로 놓인 기능(steps)과 순서를 모르는 기능(other). */
export interface GroupStep { id: string; weak?: boolean; after?: string; table?: string }
export interface FeatureGroup { id: string; name: string; line?: string; renamed?: boolean; steps: GroupStep[]; other: string[] }

/** 기능 설명(L12): 사람들이 묻는 꼴의 질문마다 여정 설명을 엮은 글 */
export interface FeatureExplanationSection { q: string; text: string; journeys: string[]; locations: string[] }
export interface FeatureExplanation { summary: string; sections: FeatureExplanationSection[]; generatedAt: string }

export interface FeatureDetail extends Feature {
  chart: PackFlow | null;
  /** 흐름도가 숨긴 단계까지 다 든 사슬(chart.more > 0 일 때만) — 같은 자리에서 펼친다 */
  chartFull?: PackFlow | null;
  impact?: FeatureImpact | null;
  rules: FeatureRule[];
  explanation?: FeatureExplanation | null;
  /** 지금 입력으로 설명을 (다시) 만들 수 있나 · 저장된 설명이 지금 코드와 다른 입력에서 나왔나 */
  explanationStatus?: { makeable: boolean; stale: boolean };
}

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/features`;

export const featureKeys = {
  list: (ws: string) => ["workspaces", ws, "features"] as const,
  detail: (ws: string, id: string) => ["workspaces", ws, "features", id] as const,
};

/** poll: 이름 짓기·묶기 요청이 도는 동안 몇 초마다 다시 읽는다 — 응답이 늦거나 끊겨도 서버가 저장한 결과가 바로 그려진다. */
export function useFeatures(ws: string | null, poll = false) {
  return useQuery({
    queryKey: featureKeys.list(ws ?? ""),
    queryFn: async () => {
      const body = await apiFetch<{ features: Feature[] | null; namedAt?: string; groups?: FeatureGroup[] | null; groupedAt?: string }>(base(ws ?? ""));
      return { features: body.features ?? [], namedAt: body.namedAt ?? "", groups: body.groups ?? [], groupedAt: body.groupedAt ?? "" };
    },
    enabled: Boolean(ws),
    staleTime: 5 * 60_000,
    refetchInterval: poll ? 4000 : false,
  });
}

export function useFeature(ws: string | null, id: string, poll = false) {
  return useQuery({
    queryKey: featureKeys.detail(ws ?? "", id),
    queryFn: () => apiFetch<FeatureDetail>(`${base(ws ?? "")}/${encodeURIComponent(id)}`),
    enabled: Boolean(ws && id),
    // 규칙을 문장으로 바꾸는 동안만 — 코드로만 적힌 규칙이 다 바뀌면 멈춘다
    refetchInterval: (query) => (poll && (query.state.data?.rules ?? []).some((r) => !r.readable) ? 4000 : false),
  });
}

/** 기능 설명 만들기·다시 만들기(모델, 한 번 부르고 끝날 때까지 기다린다) — 끝나면 기능을 다시 읽는다. */
export function useExplainFeature(ws: string, id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<{ done: number }>(`${base(ws)}/${encodeURIComponent(id)}/explain`, { method: "POST", json: {} }),
    onSettled: () => client.invalidateQueries({ queryKey: featureKeys.detail(ws, id) }),
  });
}

/** 업무 이름 짓기(모델) — 끝나면 목록·페이지를 다시 읽는다. */
export function useNameFeatures(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<unknown>(`${base(ws)}/names`, { method: "POST", json: {} }),
    // 실패(시간 초과 등)여도 서버가 끝내 저장했을 수 있으니 다시 읽는다
    onSettled: () => client.invalidateQueries({ queryKey: featureKeys.list(ws) }),
  });
}

/** 코드로만 적힌 규칙을 문장으로(모델, 작업으로 돈다) — 몇 개를 보냈는지 돌려준다. */
/** 모델이 기능을 업무 묶음 6~10개로 나눈다(같은 입력이면 보내지 않음). */
export function useGroupFeatures(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: () => apiFetch<unknown>(`${base(ws)}/groups`, { method: "POST", json: {} }),
    onSettled: () => client.invalidateQueries({ queryKey: featureKeys.list(ws) }),
  });
}

/** 묶음 이름 고치기("" = 모델 이름으로). */
export function useRenameGroup(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ group, name }: { group: string; name: string }) => apiFetch<unknown>(`${base(ws)}/groups/${encodeURIComponent(group)}`, { method: "PATCH", json: { name } }),
    onSuccess: () => client.invalidateQueries({ queryKey: featureKeys.list(ws) }),
  });
}

/** 기능을 다른 묶음으로 옮긴다(옮긴 묶음의 '그 밖의 기능'에 놓인다). */
export function useMoveFeature(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: ({ feature, group }: { feature: string; group: string }) => apiFetch<unknown>(`${base(ws)}/${encodeURIComponent(feature)}/group`, { method: "PUT", json: { group } }),
    onSuccess: () => client.invalidateQueries({ queryKey: featureKeys.list(ws) }),
  });
}

export function useNarrateRules(ws: string, id: string) {
  return useMutation({
    mutationFn: () => apiFetch<{ job: unknown; cards?: number }>(`${base(ws)}/${encodeURIComponent(id)}/rules/narrate`, { method: "POST", json: {} }),
  });
}

/** 묻기 답의 흐름 시작 API 가 어느 기능의 것인가(답 → 기능 페이지로 잇기). */
export function featureOfRoute(features: Feature[], routeKey: string): Feature | undefined {
  return features.find((f) => f.routes.some((r) => r.key === routeKey));
}

/** 코드 대상(파일 `저장소:경로[#심볼]`·API 키)이 어느 기능의 것인가 — 주 API·API·파일·화면 순으로 찾는다. */
export function featureOfTarget(features: Feature[], target: string): Feature | undefined {
  const file = target.split("#")[0] ?? target;
  const hit = (f: Feature) => f.routes.some((r) => r.key === target || (r.target.split("#")[0] ?? "") === file) || f.files.includes(file)
    || (f.journeys ?? []).some((j) => j.file === file);
  return features.find((f) => f.routes.some((r) => r.key === f.main && (r.key === target || (r.target.split("#")[0] ?? "") === file))) ?? features.find((f) => hit(f));
}

/** 기능 페이지 주소 — run 이 있으면 그 영향 분석 결과를 페이지 안에서 보여 준다. */
export function featureHref(id: string, run?: string | null): string {
  return `/features/${encodeURIComponent(id)}${run ? `?run=${encodeURIComponent(run)}` : ""}`;
}

/** 업무 동사: API 방식 → 하는 일. */
export function verbOf(label: string): "save" | "read" | "change" | "remove" | "other" {
  const m = label.split(" ")[0];
  if (m === "POST") { return "save"; }
  if (m === "GET") { return "read"; }
  if (m === "PATCH" || m === "PUT") { return "change"; }
  if (m === "DELETE") { return "remove"; }
  return "other";
}

/** 기능 지도(internal/flow FeatureMap): 업무 묶음과, 코드가 보여 주는 기능 사이 연결만. */
export type MapLinkKind = "table" | "screen" | "event";
export interface MapGroup { id: string; name: string; count: number }
/**
 * 연결 하나: table = from 이 쓴 표(via)를 to 가 읽음(쓰지 않고), screen = from 의 화면(via 파일, viaName 화면 이름)이 to 의 API 를 부름,
 * event = from 이 보낸 이벤트(via)를 배포 설정이 toFile 핸들러로 받음 — 이벤트 양 끝은 기능이 아닐 수 있다(""; 그때는 파일).
 */
export interface MapLink {
  kind: MapLinkKind; from: string; to?: string; fromGroup: string; toGroup: string;
  via: string; viaName?: string; fromFile?: string; toFile?: string;
}
/** 여러 묶음이 함께 읽는 표 — 모두를 모두와 잇기만 해서 선에서 뺐다. */
export interface SharedTable { name: string; groups: number }
export interface FeatureMap { groups: MapGroup[]; links: MapLink[]; shared: SharedTable[] }

export function useFeatureMap(ws: string | null) {
  return useQuery({
    queryKey: ["workspaces", ws ?? "", "feature-map"] as const,
    queryFn: async () => {
      const body = await apiFetch<Partial<FeatureMap>>(`/workspaces/${encodeURIComponent(ws ?? "")}/feature-map`);
      return { groups: body.groups ?? [], links: body.links ?? [], shared: body.shared ?? [] } satisfies FeatureMap;
    },
    enabled: Boolean(ws),
    staleTime: 5 * 60_000,
  });
}
