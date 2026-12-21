import { useMutation, useQuery, useQueryClient } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import type { ImpactInput } from "@/src/pages/code/impact/api";
import type { Coverage } from "@/src/shared/ui/CoverageBar";

/**
 * 변경 영향 묻기(internal/impactask, 2026-12-09 오너: 자연어로 묻는 변경 영향) — 질문 한 칸 + 선택으로 붙인 브랜치·PR.
 * 붙이면 그 diff 로, 안 붙이면 질문에서 찾은 기능·코드로 영향 분석을 돌리고 그 결과 위에서 답한다. 이어 묻기는 같은 스레드.
 * Witems 사본에 브랜치·PR 을 붙이면 맥이 git 으로 분석해 올리고(맥 요청 큐), 사본이 그 결과 위에서 답한다.
 */
export interface AskTarget {
  key: string;
  /** 코드 이름(보조 줄) */
  label: string;
  /** 업무 이름(기능) — 있으면 먼저 보인다 */
  feature?: string;
  featureId?: string;
}

export type TurnState = "finding" | "analyzing" | "mac" | "answering" | "done" | "failed";
export type MacStage = "requested" | "received" | "analyze" | "upload" | "done" | "failed";
export type AnswerSection = "summary" | "decide" | "impact" | "risk" | "test" | "people";

export interface AnswerSentence {
  section: AnswerSection;
  text: string;
  grade: string;
  /** 근거 번호(evidence 의 n) */
  refs: number[];
  /** AI 가 붙인 업무 영역 이름(영향 지도 상자) — 검증한 주장이 아니라 이름표. 옛 답에는 없다. */
  area?: string;
  /** AI 가 쓴 한 줄 요약(카드 줄) — 근거 검증은 원문(text)에. 옛 답에는 없다(화면이 원문 앞부분으로 대신). */
  headline?: string;
  /** 그 자리의 지금 동작 → 바꾼 뒤 동작 → 할 일. 「바꾼 뒤」는 코드를 읽고 낸 예상이다(확인·추정은 문장의 grade). 옛 답에는 없다. */
  change?: { now?: string; then?: string; todo?: string };
}

/** 근거 하나. line·code 는 AI 가 읽은 그 자리의 코드(줄 번호 포함) — 사람·정책·색인 밖 파일에는 없다. */
export interface AnswerRef { n: number; node: string; label: string; line?: number; code?: string }

export type FlowLayer = "ui" | "srv" | "data";
export type FlowLinkKind = "code" | "table";

/** 바꾸는 코드의 한 층(줄기의 정거장): 화면 → 서버 → 데이터. */
export interface FlowStation {
  layer: FlowLayer;
  /** 그 층에서 바뀌는 코드의 짧은 이름 */
  names: string[];
  /** names 와 같은 순서의 코드 이름 `저장소:경로#심볼` — 화면 이름을 먼저 보이려고. 옛 서버 응답에는 없다. */
  code?: string[];
}

/** 답의 업무 영역 하나가 줄기에 매달린 자리(서버가 영향 그래프의 도달 경로로 계산). */
export interface FlowArea {
  name: string;
  /** 가지가 나오는 정거장 — 없으면 호출로 안 닿는 곳 */
  station?: FlowLayer;
  kind?: FlowLinkKind;
  /** 바뀌는 코드를 직접 가진 영역 */
  start?: boolean;
  layer: FlowLayer;
  /** 이 영역을 거쳐 닿은 다른 영역 */
  links?: Array<{ from: string; kind: FlowLinkKind; n: number }>;
}

export interface Flow {
  stations: FlowStation[];
  areas: FlowArea[];
}

export type NoAIReason = "no_provider" | "env_off" | "point_off" | "no_consent" | "budget";

export interface AskAnswer {
  /** ok · AI 를 못 쓴 이유(disabled · consent_required · budget · unavailable · error) · no_code · unread(바뀐 코드가 지도에 없음) · no_target */
  status: string;
  message?: string;
  /** AI 를 못 쓴 실제 이유 — 화면이 고칠 설정으로 잇는다. */
  reason?: NoAIReason;
  items: AnswerSentence[];
  evidence: AnswerRef[];
  removed: Array<{ text: string; reason: string }>;
}

export interface AskTurn {
  id: string;
  threadId: string;
  question: string;
  prediction?: string;
  attach?: ImpactInput;
  attachLabel?: string;
  targets: AskTarget[];
  /** 대상을 질문에서 찾았다(✕ 로 뺄 수 있다) */
  found: boolean;
  runId?: string;
  requestId?: string;
  /** Witems: 맥이 어디까지 했나 */
  mac?: { stage: MacStage; error?: string; recent: boolean };
  /** 앞 차례의 대상 중 이 차례가 빼고 분석한 것(✕ · 이어 묻기의 "… 빼고") */
  leftOut?: string[];
  state: TurnState;
  answer?: AskAnswer;
  error?: string;
  createdAt: string;
  /** 마지막으로 돌리기 시작한 때 — 다시 시도하면 바뀐다(createdAt 은 대화 안 자리라 그대로) */
  startedAt?: string;
  finishedAt?: string;
  /** 이 분석이 본 코드·못 본 서브모듈(끝난 차례만, 응답할 때 계산) */
  coverage?: Coverage;
  /** 답의 영역이 바뀌는 코드에서 어떻게 번지나(끝난 차례만, 응답할 때 계산). 옛 실행이 지워졌으면 없다. */
  flow?: Flow;
  /** 문제 줄마다 그 코드의 담당자와 사람별 맡은 영역(끝난 차례만, 응답할 때 계산). 옛 실행이 지워졌으면 없다. */
  owners?: Owners;
  /** 이 변경이 닿는 곳 전부(파일 단위, 끝난 차례만, 응답할 때 계산). 옛 실행이 지워졌으면 없다. */
  places?: Places;
}

/** 영향받는 곳 하나(파일): 고칠 곳(바뀌는 코드·답이 고칠 곳이라 한 코드) 또는 확인만. */
export interface Place {
  source: string;
  path: string;
  /** 그 파일에서 닿은 첫 심볼·요청으로 닿은 라우트("POST /a → /a/:id") — 업무 이름을 찾는 데만 쓴다 */
  symbol?: string;
  api?: string;
  layer: FlowLayer;
  /** 바뀌는 코드가 없는 저장소 */
  other?: boolean;
  fix?: boolean;
  /** 분석이 호출·표로 닿았다(아니면 답만 이 파일을 근거로 들었다) */
  reached?: boolean;
  /** 이 파일을 근거로 든 답의 영역 */
  areas?: string[];
  /** 이 파일을 가리키는 답의 근거 수 */
  refs: number;
  /** 이 파일을 근거로 든 정할 것·위험 문장(answer.items 번호) */
  problems?: number[];
  /** yes 테스트가 닿음 · no 테스트가 닿지 않는 코드 · 없음 코드가 아님 */
  tested?: "yes" | "no";
  owners: Owner[];
}

export interface Places {
  list: Place[];
  /** 분석이 닿았지만 점수가 낮아 접어 둔 파일 수(전체 결과에 있다) */
  folded: number;
  /** 질문의 말이 들어 있지만 list 에 없는 파일(많이 말하는 순) — 닿는다고 확인된 곳이 아니다 */
  said?: Array<{ source: string; path: string }>;
}

export interface Owner {
  identityId: string;
  displayName: string;
}

/** 사람 한 명과 그 사람이 맡은 문제 줄의 영역들. */
export interface OwnerAreas extends Owner {
  areas: string[];
  items: number;
}

export interface Owners {
  /** 답 문장(items)과 같은 순서: 정할 것·위험 줄이 가리키는 코드의 담당자(그 밖의 줄은 빈 목록) */
  byItem: Owner[][];
  /** byItem 에 나온 사람(맡은 줄이 많은 순). 아무 줄에도 담당자가 없으면 분석 전체의 담당자(영역 없음) */
  people: OwnerAreas[];
}

export interface AskThread {
  id: string;
  title: string;
  createdAt: string;
  updatedAt: string;
  turnCount: number;
  lastState?: TurnState;
  /** 마지막 차례의 답 상태 — `no_code` 면 목록에 '코드 변경 없음'. */
  lastStatus?: string;
  turns?: AskTurn[];
}

export interface AskBody {
  threadId?: string;
  question: string;
  prediction?: string;
  attach?: ImpactInput;
  targets?: AskTarget[];
}

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}`;

export const askKeys = {
  threads: (ws: string) => ["workspaces", ws, "impact", "threads"] as const,
  thread: (ws: string, id: string) => ["workspaces", ws, "impact", "thread", id] as const,
};

export const working = (state: TurnState | undefined) => state !== undefined && state !== "done" && state !== "failed";

function normalizeTurn(t: AskTurn): AskTurn {
  const a = t.answer;
  const places = t.places && { ...t.places, list: (t.places.list ?? []).map((p) => ({ ...p, owners: p.owners ?? [] })) };
  return { ...t, targets: t.targets ?? [], ...(places ? { places } : {}), answer: a && { ...a, items: (a.items ?? []).map((x) => ({ ...x, refs: x.refs ?? [] })), evidence: a.evidence ?? [], removed: a.removed ?? [] } };
}

/** 최근 질문(최근 것 먼저). 돌아올 때마다 다시 읽는다(그 사이 끝난 질문이 '답하는 중'으로 남지 않게). */
export function useAskThreads(ws: string | null) {
  return useQuery({
    queryKey: askKeys.threads(ws ?? ""),
    queryFn: async () => (await apiFetch<{ threads: AskThread[] | null }>(`${wsPath(ws ?? "")}/impact/threads?limit=20`)).threads ?? [],
    enabled: Boolean(ws),
    refetchOnMount: "always",
    refetchInterval: (query) => ((query.state.data ?? []).some((th) => working(th.lastState)) ? 3000 : false),
  });
}

/** 스레드 하나 — 답하는 중이면 1.5초마다, 맥을 기다리면 5초마다 다시 읽는다(읽을 때 서버가 맥 진행을 확인한다). */
export function useAskThread(ws: string | null, id: string) {
  return useQuery({
    queryKey: askKeys.thread(ws ?? "", id),
    queryFn: async () => {
      const th = await apiFetch<AskThread>(`${wsPath(ws ?? "")}/impact/threads/${encodeURIComponent(id)}`);
      return { ...th, turns: (th.turns ?? []).map((turn) => normalizeTurn(turn)) };
    },
    enabled: Boolean(ws && id),
    // 다시 시도한 가운데 차례도 진행 중이면 계속 받아 온다(끝 차례만 보지 않는다)
    refetchInterval: (query) => {
      const live = (query.state.data?.turns ?? []).filter((x) => working(x.state));
      if (live.length === 0) { return false; }
      return live.every((x) => x.state === "mac") ? 5000 : 1500;
    },
  });
}

/** 묻기 — 새 질문·이어 묻기·대상 빼고 다시. 받은 차례를 스레드 끝에 바로 붙여 누르자마자 진행이 보이게 한다. */
export function useAsk(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (body: AskBody) => normalizeTurn((await apiFetch<{ turn: AskTurn }>(`${wsPath(ws)}/impact/ask`, { method: "POST", json: body })).turn),
    onSuccess: (turn) => {
      client.setQueryData<AskThread>(askKeys.thread(ws, turn.threadId), (old) => old && { ...old, turns: [...(old.turns ?? []), turn], turnCount: old.turnCount + 1, lastState: turn.state });
      void client.invalidateQueries({ queryKey: askKeys.thread(ws, turn.threadId) });
      void client.invalidateQueries({ queryKey: askKeys.threads(ws) });
    },
  });
}

/** 답을 끝내지 못한 차례(실패했거나 AI 가 답을 쓰지 못함)는 같은 질문을 그 자리에서 다시 돌릴 수 있다. */
export function retryable(turn: AskTurn): boolean {
  return turn.state === "failed" || (turn.state === "done" && (turn.answer?.status === "error" || turn.answer?.status === "unavailable"));
}

/** 다시 시도 — 실패한 차례를 그 자리에서 다시 돌린다. 받은 차례(진행 중)로 그 자리를 바꾼다 — 대화 안 순서는 그대로(서버도 created_at 을 두고 started_at 만 바꾼다). */
export function useRetryTurn(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: async (turnId: string) => normalizeTurn((await apiFetch<{ turn: AskTurn }>(`${wsPath(ws)}/impact/turns/${encodeURIComponent(turnId)}/retry`, { method: "POST" })).turn),
    onSuccess: (turn) => {
      client.setQueryData<AskThread>(askKeys.thread(ws, turn.threadId), (old) => {
        if (!old) { return old; }
        const turns = (old.turns ?? []).map((x) => (x.id === turn.id ? turn : x));
        return { ...old, turns, lastState: turns[turns.length - 1]?.state ?? old.lastState };
      });
      void client.invalidateQueries({ queryKey: askKeys.thread(ws, turn.threadId) });
      void client.invalidateQueries({ queryKey: askKeys.threads(ws) });
    },
  });
}
