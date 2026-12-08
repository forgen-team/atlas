import { keepPreviousData, useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { useCallback, useEffect, useState } from "react";
import { ApiError, apiFetch, describeError } from "@/src/shared/api/client";
import { cardKeys } from "@/src/shared/api/cards";
import { t, useT } from "@/src/shared/i18n";
import { useIncludeNoise, withNoise } from "@/src/shared/lib/noise";
import { useReadOnly } from "@/src/shared/lib/read-only";
import type { Evidence } from "@/src/shared/api/knowledge";
import type { Trace } from "../api";

/** 사용자 여정 계약(journey-contract.md): GET …/flow/journeys · journeys/{id} · search?scope=journey|erd. */
export interface JourneySummary {
  /** 불투명 id — 경로에 넣을 때 encodeURIComponent */
  id: string;
  area: { id: string; name: string } | null;
  /** 사람이 쓴 이름(`결제 화면 › 결제`) 또는 생성된 일 이름, 없으면 대체 이름(`PaymentPage.vue › onPay`) */
  name: string;
  named: boolean;
  /** 이름 출처: code = 코드에 사람이 쓴 글자(라우트 제목·메뉴·제목·버튼), generated = 생성, fallback = 대체 이름 */
  nameSource?: "code" | "generated" | "fallback";
  /** action = 버튼 하나(버튼 → 처리 함수 → HTTP), function = HTTP 를 부르는 화면 함수 */
  kind?: "action" | "function";
  screen: { file: string; route: string | null };
  function: string;
  stepCount: number | null;
  generatedAt: string | null;
}

export interface NarrationCard { id: string; title: string; grade: string; status: string }
export interface NarrationBranch { when: string; then: string; location: string }

export interface NarrationStep {
  text: string;
  /** 이 단계의 코드 사슬(Trace step id) */
  nodes: string[];
  cards: NarrationCard[];
  branches: NarrationBranch[];
  unknown: boolean;
  /** 깊이 한도까지만 따라간 곳(서버가 붙임) — 점선 단계 */
  cut?: boolean;
  /** 근거 칩(표 제외 앞 2개 노드)의 저장된 코드 — id = 노드 id, 위치·줄 범위·커밋·발췌(마스킹됨) */
  evidence?: Evidence[] | null;
}

export interface Narration {
  name: string;
  generatedAt: string;
  commit: string | null;
  model: string;
  steps: NarrationStep[];
  stale: boolean;
}

/** 코드에서 뽑은 갈래 조건(사슬 함수 안 if·guard·switch) */
export interface BranchPoint { node: string; kind: "if" | "guard" | "switch"; cond: string; location: string }

export interface JourneyDetail {
  /** journey.id 는 지금 id — 버튼 여정에 접힌 옛 id 로 불러도 새 id 가 온다 */
  journey: JourneySummary;
  trace: Trace;
  branches?: BranchPoint[];
  narration: Narration | null;
}

export interface JourneyMatch {
  kind: "name" | "step" | "code";
  step: number | null;
  text: string;
  stage: string | null;
  node: string | null;
}

export interface JourneyHit { journey: JourneySummary; match: JourneyMatch }

export interface JourneyFilter { area?: string; file?: string; route?: string }

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/flow`;
const query = (params: Record<string, string | undefined>) => {
  const s = new URLSearchParams(Object.entries(params).filter((e): e is [string, string] => Boolean(e[1]))).toString();
  return s ? `?${s}` : "";
};

export const journeyKeys = {
  list: (ws: string, f: JourneyFilter, noise: boolean) => ["flow", ws, "journeys", f.area ?? "", f.file ?? "", f.route ?? "", noise] as const,
  detail: (ws: string, id: string, noise: boolean) => ["flow", ws, "journey", id, noise] as const,
  search: (ws: string, scope: string, q: string, noise: boolean) => ["flow", ws, "search", scope, q, noise] as const,
};

/** 업무 이름 `결제 › 결제하기`(영역이 없으면 일 이름만). */
export const journeyName = (j: JourneySummary): string => (j.area ? `${j.area.name} › ${j.name}` : j.name);

/** 영역별 묶음(서버 정렬 순서를 지킨다). */
export function groupByArea<T>(items: T[], areaOf: (t: T) => JourneySummary["area"]): Array<{ key: string; name: string; items: T[] }> {
  const groups: Array<{ key: string; name: string; items: T[] }> = [];
  for (const it of items) {
    const a = areaOf(it);
    const key = a?.id ?? "";
    const g = groups.find((x) => x.key === key);
    if (g) { g.items.push(it); } else { groups.push({ key, name: a?.name ?? t("code.journey.no_area"), items: [it] }); }
  }
  return groups;
}

/** 목록 응답: autoNarrate = 설명 없는 여정이 수집 뒤 자동으로 생성되는가(AI·동의가 켜진 맥, 또는 그 맥의 사본). */
interface JourneyList { journeys: JourneySummary[]; autoNarrate: boolean }

function useJourneyList<T>(ws: string, filter: JourneyFilter, enabled: boolean, select: (list: JourneyList) => T) {
  const noise = useIncludeNoise();
  return useQuery({
    queryKey: journeyKeys.list(ws, filter, noise),
    queryFn: async (): Promise<JourneyList> => {
      const body = await apiFetch<{ journeys: JourneySummary[] | null; autoNarrate?: boolean }>(withNoise(`${base(ws)}/journeys${query({ ...filter })}`, noise));
      return { journeys: body.journeys ?? [], autoNarrate: body.autoNarrate === true };
    },
    enabled: enabled && ws !== "",
    select,
  });
}

const selectJourneys = (list: JourneyList) => list.journeys;
const selectAuto = (list: JourneyList) => list.autoNarrate;

export function useJourneys(ws: string, filter: JourneyFilter = {}, enabled = true) {
  return useJourneyList(ws, filter, enabled, selectJourneys);
}

/** 단독판 [설명 만들기] 자리의 W 문구 — 목록의 설명 없는 여정에도 같은 말을 쓴다. */

/**
 * 설명 없는 여정에 붙일 한마디: 자동 생성이 켜져 있으면 S "설명 준비 중", W "맥에서 생성돼요".
 * 꺼져 있으면(AI 꺼짐·동의 없음) 아무것도 붙이지 않는다 — 준비 중이 거짓이 되므로.
 */
export function usePendingNote(ws: string, enabled = true): (j: JourneySummary) => string | null {
  const readOnly = useReadOnly();
  const auto = useJourneyList(ws, {}, enabled, selectAuto).data === true;
  const tr = useT();
  return useCallback((j: JourneySummary) => (j.named || !auto ? null : tr(readOnly ? "code.journey.mac_only" : "code.journey.pending")), [auto, readOnly, tr]);
}

export function useJourney(ws: string, id: string | null) {
  const noise = useIncludeNoise();
  return useQuery({
    queryKey: journeyKeys.detail(ws, id ?? "", noise),
    queryFn: () => apiFetch<JourneyDetail>(withNoise(`${base(ws)}/journeys/${encodeURIComponent(id ?? "")}`, noise)),
    enabled: id !== null && id !== "",
  });
}

/** 입력마다 바뀌는 값을 잠시 묵혀 요청 수를 줄인다. */
export function useDebounced<T>(value: T, ms = 250): T {
  const [v, setV] = useState(value);
  useEffect(() => {
    const t = setTimeout(() => setV(value), ms);
    return () => clearTimeout(t);
  }, [value, ms]);
  return v;
}

export function useJourneySearch(ws: string, q: string) {
  const noise = useIncludeNoise();
  const term = useDebounced(q.trim());
  return useQuery({
    queryKey: journeyKeys.search(ws, "journey", term, noise),
    queryFn: async () => (await apiFetch<{ journeys: JourneyHit[] | null }>(withNoise(`${base(ws)}/search${query({ q: term, scope: "journey" })}`, noise))).journeys ?? [],
    enabled: term !== "",
    placeholderData: keepPreviousData,
  });
}

/** 관계도 검색: 맞은 행·표 id. erdScope = system | area:<id> | component:<id>. */
export function useErdSearch(ws: string, q: string, erdScope: string) {
  const noise = useIncludeNoise();
  const term = useDebounced(q.trim());
  return useQuery({
    queryKey: journeyKeys.search(ws, `erd:${erdScope}`, term, noise),
    queryFn: async () => (await apiFetch<{ items: string[] | null }>(withNoise(`${base(ws)}/search${query({ q: term, scope: "erd", erdScope })}`, noise))).items ?? [],
    enabled: term !== "",
  });
}

/** 서버가 준 문구는 그대로(AI 꺼짐·동의 없음 등), 그 밖은 공용 문구. */
export function errorText(error: unknown): string {
  return error instanceof ApiError && error.message && !error.message.startsWith("HTTP ") ? error.message : describeError(error);
}

const RUNNING_POLL_MS = 2000;

/**
 * 설명 만들기·다시 생성(단독판만). 200 = 새 상세, 202 `{state:"running"}` = 끝날 때까지 상세를 다시 읽는다.
 * running 은 생성 시각이 바뀌거나 설명이 생기면 끝난다.
 */
export function useNarrate(ws: string, id: string, onError: (error: unknown) => void) {
  const client = useQueryClient();
  const noise = useIncludeNoise();
  const key = journeyKeys.detail(ws, id, noise);
  const [since, setSince] = useState<string | null | undefined>(undefined);
  const detail = useQuery({
    queryKey: key,
    queryFn: () => apiFetch<JourneyDetail>(withNoise(`${base(ws)}/journeys/${encodeURIComponent(id)}`, noise)),
    enabled: since !== undefined,
    refetchInterval: since !== undefined ? RUNNING_POLL_MS : false,
  });
  const now = detail.data?.narration?.generatedAt ?? null;
  const running = since !== undefined && now === since;
  useEffect(() => {
    if (since !== undefined && now !== since) { setSince(undefined); }
  }, [since, now]);
  const mutation = useMutation({
    mutationFn: () => apiFetch<JourneyDetail | { state: string }>(`${base(ws)}/journeys/${encodeURIComponent(id)}/narrate`, { method: "POST", json: {} }),
    onError,
    onSuccess: (body) => {
      if ("journey" in body) { client.setQueryData(key, body); return; }
      setSince(client.getQueryData<JourneyDetail>(key)?.narration?.generatedAt ?? null);
    },
  });
  return { run: () => mutation.mutate(), busy: mutation.isPending || running, error: mutation.error };
}

/** [설명이 틀려요 → 물어볼 것에 넣기]: step 1부터(0 = 전체). */
export function useReportJourney(ws: string, id: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (body: { step: number; text: string }) => apiFetch<{ question: { id: string } }>(`${base(ws)}/journeys/${encodeURIComponent(id)}/report`, { method: "POST", json: body }),
    onSuccess: () => client.invalidateQueries({ queryKey: cardKeys.queue(ws) }),
  });
}
