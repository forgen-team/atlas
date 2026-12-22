/** Shapes and calls of internal/http/ask.go (설계 §9.5 POST …/ask SSE, 대화 목록·내보내기·카드로 저장). */
import { useMutation, useQuery, useQueryClient, type QueryClient } from "@tanstack/react-query";
import { apiFetch, errorFromBody, errorFromText } from "@/src/shared/api/client";
import type { Card, Evidence, Grade, Verification } from "@/src/shared/api/knowledge";
import { apiBase } from "@/src/shared/config/runtime";
import { withNoise } from "@/src/shared/lib/noise";
import type { Coverage } from "@/src/shared/ui/CoverageBar";

export type PackSource = "card" | "symbol" | "code" | "item" | "flow" | "impact";

export interface PackItem {
  ref: string;
  source: PackSource;
  score: number;
  matched: string[] | null;
  label: string;
  cardId?: string;
  cardTitle?: string;
  /** 카드 근거일 때 그 카드의 확인 상태 — confirmed 가 아니면 "확인 전" */
  cardStatus?: string;
  claim?: string;
  evidence: Evidence;
}

export interface Pack {
  question: string;
  snapshotGroup: string;
  concepts: Array<{ key: string; terms: string[] | null; ident?: boolean }> | null;
  items: PackItem[] | null;
  hash: string;
  /** 노이즈(테스트·생성 파일·문서 저장소의 코드)로 뺀 후보 수 */
  hidden?: number;
  /** 질문의 API 호출 사슬(정적 분석) — 찾았을 때만. 단계의 ref 가 그 코드의 근거 항목 */
  flow?: PackFlow;
  /** "바꾸면 어디까지 닿나" 질문(impact)이면 그 표시 */
  intent?: "impact";
  /** 영향 범위 질문의 영향 지도(정적 분석): 바뀌는 데이터(표)와 그것을 정의·이관·쓰기·읽기·타입·호출하는 곳 */
  impact?: PackImpact;
}

export interface PackImpactPlace {
  kind: "define" | "migration" | "write" | "read" | "type" | "screen" | "value";
  op?: string;
  source: string;
  path: string;
  symbol?: string;
  line?: number;
  via?: string;
  ref?: string;
}

export interface PackImpact {
  tables: Array<{ name: string; why: string[]; places: PackImpactPlace[]; more?: number }>;
}

export interface PackFlowStep {
  id: string;
  parent?: string;
  kind: "screen" | "file" | "function" | "http" | "route" | "handler" | "table";
  label: string;
  sub?: string;
  source: string;
  op?: string;
  target?: string;
  ref?: string;
  caller?: boolean;
  /** 화면 전용: 답에 나온 단계만 볼 때 중간 단계를 건너뛰고 이은 단계 */
  gap?: boolean;
}

export interface PackFlow {
  start: string;
  label: string;
  steps: PackFlowStep[];
  more: number;
  others?: Array<{ start: string; label: string }>;
  /** 같은 요청을 보내는 입력 화면(최대 3) — 대표(main, steps 의 첫 화면 단계와 같은 파일)가 먼저. 옛 답에는 없다 */
  screens?: PackFlowScreen[];
  /** 동작 경로(서버 internal/ask flowpath.go — 정적 분석, AI 아님): 누르는 곳 → 거치는 곳, 단계마다 갈라지는 조건과 저장. 옛 답에는 없다 */
  path?: PathStep[];
  /** 경로가 단계를 덜어 냈을 때(읽거나 계산만 하는 함수) 사슬의 전체 단계 수 */
  pathTotal?: number;
  /** 경로에 그리지 않은 단계(상한 12, 넘는 수는 pathTotal 에서 뺀 나머지) — 함수 이름과 위치. */
  pathOmitted?: PathOmit[];
}

/** 경로에서 빠진 단계: 함수 · 위치 · 근거. */
export interface PathOmit { func: string; loc: PathLoc; ref?: string }

/** 동작 경로 한 단계: press = 사람이 누르는 화면, pass = 요청이 거치는 코드(layer: 요청 함수 · API · 서버 함수). */
export interface PathStep {
  kind: "press" | "pass";
  layer: "screen" | "client" | "route" | "function";
  title: string;
  /** 화면에서 요청을 보내는 핸들러 함수 이름 */
  func?: string;
  /** 호출 사슬 단계 id(PackFlowStep.id) */
  step?: string;
  loc: PathLoc;
  /** loc 줄의 코드 */
  code?: string;
  /** loc 줄을 든 근거 E 번호 */
  ref?: string;
  conds?: PathCond[];
  /** 싣지 않은 조건 수 */
  more?: number;
  writes?: PathWrite[];
  /** 이 단계가 읽는 표 */
  reads?: PathRead[];
  /** 프로세스 밖으로 보내는 호출(이벤트 · HTTP · 큐 · 메일) */
  sends?: PathLine[];
}

export interface PathLoc { source: string; path: string; line?: number }

/** 코드 한 줄(여러 줄 문장은 이어 붙임). not: 이 조건이 아닐 때(else). */
/** to: 보냄 줄의 대상(보내는 명령 · 받는 쪽 · 주소). */
export interface PathLine { line: number; code: string; not?: boolean; to?: string }

/** 갈라지는 조건: when(분기 줄, 없으면 언제나) 에서 then(거부 throw · 가드 guard · 오류 응답 reply · 화면이 요청을 보내는 분기 branch). 단계와 같은 파일. */
export interface PathCond {
  kind: "throw" | "guard" | "reply" | "branch";
  when?: PathLine;
  then: PathLine;
  message?: string;
  ref?: string;
}

/** 저장: 표(사슬의 이름, name 은 코드 이름이 다를 때) · 동작 · 칼럼 · 분기. line 0 = 사슬은 이 표를 쓴다고 하지만 코드에서 못 읽음. */
export interface PathWrite {
  table: string;
  name?: string;
  op: "insert" | "update" | "delete" | "upsert";
  columns?: string[];
  when?: PathLine;
  line?: number;
  code?: string;
  ref?: string;
}

/** 단계가 읽는 표: line 0(없음) 이면 사슬이 읽는다고 한 표(코드 줄은 못 읽음). */
export interface PathRead {
  table: string;
  name?: string;
  line?: number;
  code?: string;
  ref?: string;
}

/** 업무 이름은 답의 names[ref] */
export interface PackFlowScreen {
  /** 파일 이름 */
  label: string;
  /** "경로:줄" — 요청 훅을 부르는 줄 */
  sub?: string;
  /** 저장소 */
  source: string;
  /** "저장소:경로" (지도 파일 키) */
  target?: string;
  /** 그 화면 코드의 근거 E 번호 */
  ref?: string;
  /** 대표 화면 */
  main?: boolean;
  /** 그 화면을 여는 곳: 템플릿에 이 화면을 쓰는 파일 경로(같은 저장소, 페이지 먼저, 최대 4) */
  entries?: string[];
}

/** 처음 쓰는 사람이 한 번에 눌러 볼 예시(internal/ask ExamplesFor) — 이 작업 공간 코드에서 뽑았다. */
export interface Examples {
  asks: Array<{ start: string; label: string; callers: number }>;
  changes: Array<{ target: string; label: string; churn?: number; rules?: number; window?: string }>;
}

export interface Cited {
  ref: string;
  verify: Verification;
}

/** 답에서 문장이 맡은 자리(서버 internal/ask Role*) — 역할 전에 저장한 답은 없다. change·check·safe 는 영향 범위 질문의 곳. */
export type ClaimRole = "answer" | "behavior" | "condition" | "note" | "change" | "check" | "safe";

export interface AnswerClaim {
  role?: ClaimRole;
  text: string;
  grade: Grade;
  conflict: boolean;
  evidence: Cited[] | null;
}

/** 모름 하나. 세부(본 근거·빠진 것·다음에 볼 곳·물어볼 사람)가 없는 것은 옛 답. */
export interface Unknown {
  question: string;
  why: string;
  fromClaim?: string;
  evidenceIds?: string[];
  missing?: string;
  lookNext?: string[];
  /** 그 코드를 최근 고친 사람(git 이력) — 모델이 쓴 이름이 아니다. */
  askWho?: Array<{ name: string; commits?: number; lastAt?: string; window?: string }>;
}

export interface PredictionDiff {
  matched: number[] | null;
  missed: number[] | null;
  wrong: string[] | null;
  found: string[] | null;
}

export interface Answer {
  mode: "llm" | "pack_only" | "error";
  reason?: string;
  claims: AnswerClaim[] | null;
  unknowns: Unknown[] | null;
  unseen: string[] | null;
  removed: Array<{ claim: string; ref?: string; reason: string }> | null;
  removedEvidence: number;
  removedClaims: number;
  model?: string;
  prediction?: PredictionDiff | null;
  /** 흐름도 단계의 업무 이름(근거 번호 → 이름, AI 가 붙인 이름표 — 검증한 주장이 아니다) */
  names?: Record<string, string>;
  /** 질문을 한눈에 답하는 블록(AI 가 고른 종류, 행마다 받치는 답 문장 번호 — 검증에서 빠진 문장은 서버가 뺐다). 옛 답에는 없다 */
  hero?: Hero | null;
  /** 같은 답의 다른 블록(누르면 주인공 자리로) */
  faces?: Hero[] | null;
  /** 어떻게 도는지 한 문장(AI 가 답 문장에서 쓰고 서버가 검증 — 받치는 문장이 빠졌으면 서버가 뺐다). 옛 답에는 없다 */
  conclusion?: Conclusion | null;
}

/** 결론 한 문장과 그것이 요약한 답 문장 번호(1부터). */
export interface Conclusion {
  text: string;
  claims: number[];
}

export type HeroKind = "fields" | "steps" | "checks" | "people";

export interface HeroItem {
  label: string;
  key?: string;
  detail?: string;
  default?: string;
  rule?: string;
  layer?: string;
  group?: string;
  optional?: boolean;
  sub?: boolean;
  auto?: boolean;
  /** 답 문장이 아니라 이 코드(근거 ref)에서 읽은 줄 — 목록 값의 요소 칸. claims 는 비어 있다 */
  ref?: string;
  /** 받치는 답 문장 번호(1부터, answer.claims 순서) */
  claims: number[];
}

export interface Hero {
  kind: HeroKind;
  items: HeroItem[];
}

export interface Turn {
  id: string;
  threadId: string;
  question: string;
  prediction?: string;
  pack: Pack;
  answer: Answer | null;
  cardId?: string;
  createdAt: string;
  /** 이 답이 본 코드·못 본 서브모듈(응답할 때 계산, 저장하지 않음) */
  coverage?: Coverage;
}

export interface Thread {
  id: string;
  title: string;
  createdAt: string;
  lastAt: string;
  turnCount: number;
  turns?: Turn[] | null;
}

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}`;

export const askKeys = {
  threads: (ws: string) => ["workspaces", ws, "ask", "threads"] as const,
  thread: (ws: string, id: string) => ["workspaces", ws, "ask", "thread", id] as const,
};

export function useExamples(ws: string | null) {
  return useQuery({
    queryKey: ["workspaces", ws ?? "", "ask", "examples"],
    queryFn: () => apiFetch<Examples>(`${wsPath(ws ?? "")}/ask/examples`),
    enabled: Boolean(ws),
    staleTime: 5 * 60_000,
  });
}

export function useThreads(ws: string | null) {
  return useQuery({
    queryKey: askKeys.threads(ws ?? ""),
    queryFn: async () => (await apiFetch<{ threads: Thread[] | null }>(`${wsPath(ws ?? "")}/ask/threads`)).threads ?? [],
    enabled: Boolean(ws),
  });
}

export function useThread(ws: string | null, id: string | null) {
  return useQuery({
    queryKey: askKeys.thread(ws ?? "", id ?? ""),
    queryFn: () => apiFetch<Thread>(`${wsPath(ws ?? "")}/ask/threads/${encodeURIComponent(id ?? "")}`),
    enabled: Boolean(ws && id),
  });
}

/** 지운 대화 캐시 빼기 — 대화 화면이 그 thread 구독을 끊은 뒤에 부른다. */
export function forgetThread(client: QueryClient, ws: string, id: string) {
  client.removeQueries({ queryKey: askKeys.thread(ws, id), exact: true });
}

export function useDeleteThread(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (id: string) => apiFetch<void>(`${wsPath(ws)}/ask/threads/${encodeURIComponent(id)}`, { method: "DELETE" }),
    // 지운 대화는 다시 부르지 않는다(QA-39): 최근 대화 목록만 다시 읽는다. ["…","ask"] 전체를 무효화하면
    // 아직 붙어 있는 대화 화면이 지운 thread 를 GET 해 404 가 한 번 더 났다. 그 대화 캐시는 화면이 구독을 끊은 뒤 forgetThread 로 뺀다
    // (붙어 있는 동안 빼면 다음 그리기에서 쿼리를 새로 만들어 다시 부른다).
    onMutate: (id) => client.cancelQueries({ queryKey: askKeys.thread(ws, id), exact: true }),
    onSuccess: () => client.invalidateQueries({ queryKey: askKeys.threads(ws) }),
  });
}

export function useSaveCard(ws: string, threadId: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (turnId: string) =>
      apiFetch<{ card: Card; questions: Card[] | null }>(`${wsPath(ws)}/ask/turns/${encodeURIComponent(turnId)}/save-card`, { method: "POST", json: {} }),
    onSuccess: () => Promise.all([
      client.invalidateQueries({ queryKey: askKeys.thread(ws, threadId) }),
      client.invalidateQueries({ queryKey: ["workspaces", ws, "cards"] }),
      client.invalidateQueries({ queryKey: ["workspaces", ws, "review-queue"] }),
    ]),
  });
}

/** 대화 마크다운(GET …/export?format=md) — `대화 복사` 가 클립보드에 넣는다(재설계 §2-10, 옛 `대화 내보내기`). */
export async function fetchThreadMarkdown(ws: string, threadId: string): Promise<string> {
  const res = await fetch(`${apiBase()}${wsPath(ws)}/ask/threads/${encodeURIComponent(threadId)}/export?format=md`, { headers: { Accept: "text/markdown" } });
  const text = await res.text();
  if (!res.ok) { throw errorFromText(res.status, text); }
  return text;
}

export interface AskRequest {
  threadId?: string;
  question: string;
  prediction?: string;
  /** 다시 묻는 실패한 차례(답 mode error) — 새 차례가 그 자리를 대신한다 */
  retryOf?: string;
}

export interface StreamEvent {
  event: string;
  data: Record<string, unknown>;
}

/** SSE 한 덩어리("event: x\ndata: {...}")를 읽는다. 알 수 없는 줄은 건너뛴다. */
function parseBlock(block: string): StreamEvent | null {
  let event = "message";
  let data = "";
  for (const line of block.split("\n")) {
    if (line.startsWith("event: ")) { event = line.slice(7).trim(); }
    if (line.startsWith("data: ")) { data += line.slice(6); }
  }
  if (!data) { return null; }
  try {
    return { event, data: JSON.parse(data) as Record<string, unknown> };
  } catch (err) {
    console.warn("atlas: bad ask event", event, err);
    return null;
  }
}

/** POST …/ask 를 열고 이벤트가 올 때마다 onEvent 를 부른다(EventSource 는 POST 를 못 해서 fetch 로 읽는다). */
export async function streamAsk(ws: string, body: AskRequest, onEvent: (e: StreamEvent) => void, signal?: AbortSignal, noise = false): Promise<void> {
  const res = await fetch(`${apiBase()}${withNoise(`${wsPath(ws)}/ask`, noise)}`, {
    method: "POST",
    headers: { Accept: "text/event-stream", "Content-Type": "application/json" },
    body: JSON.stringify(body),
    signal,
  });
  if (!res.ok) {
    const err = (await res.json().catch((cause: unknown) => {
      console.warn("atlas: ask error body is not JSON", res.status, cause);
      return {};
    })) as unknown;
    throw errorFromBody(res.status, err);
  }
  if (!res.body) {
    for (const block of (await res.text()).split("\n\n")) { emit(block, onEvent); }
    return;
  }
  const reader = res.body.getReader();
  const decoder = new TextDecoder();
  let buffer = "";
  for (;;) {
    const { done, value } = await reader.read();
    if (done) { break; }
    buffer += decoder.decode(value, { stream: true });
    let cut = buffer.indexOf("\n\n");
    while (cut >= 0) {
      emit(buffer.slice(0, cut), onEvent);
      buffer = buffer.slice(cut + 2);
      cut = buffer.indexOf("\n\n");
    }
  }
  emit(buffer, onEvent);
}

function emit(block: string, onEvent: (e: StreamEvent) => void) {
  const parsed = parseBlock(block.trim());
  if (parsed && parsed.event !== "ping") { onEvent(parsed); }
}
