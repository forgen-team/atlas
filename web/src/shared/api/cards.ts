import { useMutation, useQuery, useQueryClient, type QueryClient, type QueryKey } from "@tanstack/react-query";
import { apiBase } from "@/src/shared/config/runtime";
import { changesStatus } from "@/src/shared/lib/knowledge-labels";
import { t } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { apiFetch, describeError, errorFromText } from "./client";
import type { Card, Claim, JudgeAction, QueueItem, RelatedLink, ReviewBoard, ReviewCounts, ReviewStatus, ReviewTab, RuleDigest, Verdict } from "./knowledge";

const wsPath = (ws: string) => `/workspaces/${encodeURIComponent(ws)}`;

export const cardKeys = {
  all: (ws: string) => ["workspaces", ws, "cards"] as const,
  list: (ws: string, filter: CardFilter) => ["workspaces", ws, "cards", "list", filter] as const,
  detail: (ws: string, id: string) => ["workspaces", ws, "cards", "detail", id] as const,
  links: (ws: string, id: string) => ["workspaces", ws, "cards", "links", id] as const,
  queue: (ws: string) => ["workspaces", ws, "review-queue"] as const,
  tab: (ws: string, tab: ReviewTab) => ["workspaces", ws, "review-queue", "tab", tab] as const,
  counts: (ws: string) => ["workspaces", ws, "review-queue", "counts"] as const,
  /** 판정하면 지금 상태가 바뀌어 review-queue 아래에 둔다(같이 다시 읽힌다). */
  changes: (ws: string, week: string) => ["workspaces", ws, "review-queue", "rule-changes", week] as const,
  board: (ws: string, group: ReviewGroupBy) => ["workspaces", ws, "review-board", group] as const,
  boards: (ws: string) => ["workspaces", ws, "review-board"] as const,
  today: (ws: string) => ["workspaces", ws, "today-cards"] as const,
  areas: (ws: string) => ["workspaces", ws, "cards", "areas"] as const,
};

/** GET …/cards 거르기(빈 값은 보내지 않는다). 등급은 API 가 거르지 않아 화면에서 거른다. */
export interface CardFilter {
  kind?: string;
  status?: string;
  q?: string;
}

function query(params: Record<string, string | undefined>): string {
  const search = new URLSearchParams();
  for (const [key, value] of Object.entries(params)) {
    if (value) { search.set(key, value); }
  }
  const text = search.toString();
  return text ? `?${text}` : "";
}

export function useCards(ws: string | null, filter: CardFilter) {
  return useQuery({
    queryKey: cardKeys.list(ws ?? "", filter),
    queryFn: async () => (await apiFetch<{ cards: Card[] | null }>(`${wsPath(ws ?? "")}/cards${query({ ...filter })}`)).cards ?? [],
    enabled: Boolean(ws),
  });
}

export function useCard(ws: string | null, id: string | null) {
  return useQuery({
    queryKey: cardKeys.detail(ws ?? "", id ?? ""),
    queryFn: () => apiFetch<Card>(`${wsPath(ws ?? "")}/cards/${encodeURIComponent(id ?? "")}`),
    enabled: Boolean(ws && id),
  });
}

export function useCardLinks(ws: string | null, id: string | null) {
  return useQuery({
    queryKey: cardKeys.links(ws ?? "", id ?? ""),
    queryFn: async () => (await apiFetch<{ links: RelatedLink[] | null }>(`${wsPath(ws ?? "")}/cards/${encodeURIComponent(id ?? "")}/links`)).links ?? [],
    enabled: Boolean(ws && id),
  });
}

export function useReviewQueue(ws: string | null, tab: ReviewTab, enabled = true) {
  return useQuery({
    queryKey: cardKeys.tab(ws ?? "", tab),
    queryFn: async () => (await apiFetch<{ items: QueueItem[] | null }>(`${wsPath(ws ?? "")}/review-queue${query({ tab })}`)).items ?? [],
    enabled: Boolean(ws) && enabled,
  });
}

/** 업무 영역 id → 이름(GET …/flow/system 의 areas). 카드의 areaId 를 사람 말로 바꾸는 데만 쓴다 — 못 읽으면 빈 표. */
export function useAreaNames(ws: string | null, enabled: boolean) {
  return useQuery({
    queryKey: cardKeys.areas(ws ?? ""),
    queryFn: async () => {
      const flow = await apiFetch<{ areas: Array<{ id: string; name: string }> | null }>(`${wsPath(ws ?? "")}/flow/system`);
      return new Map((flow.areas ?? []).map((a) => [a.id, a.name]));
    },
    enabled: Boolean(ws) && enabled,
    staleTime: 60_000,
  });
}

/** 새 규칙 묶기: 파일(근거 코드 경로) · 업무 영역 */
export type ReviewGroupBy = "file" | "area";

/** 맞는지 볼 것(GET …/review?group=): 묶음 · 판단 행 · 자동 확인 표. 숫자는 board.counts 하나만 쓴다. */
export function useReviewBoard(ws: string | null, group: ReviewGroupBy, enabled = true) {
  return useQuery({
    queryKey: cardKeys.board(ws ?? "", group),
    queryFn: () => apiFetch<ReviewBoard>(`${wsPath(ws ?? "")}/review${query({ group })}`),
    enabled: Boolean(ws) && enabled,
  });
}

/** 규칙 바뀜 한 주(week 가 비면 이번 주) — GET …/rule-changes?week= */
export function useRuleChanges(ws: string | null, week: string, enabled = true) {
  return useQuery({
    queryKey: cardKeys.changes(ws ?? "", week),
    queryFn: () => apiFetch<RuleDigest>(`${wsPath(ws ?? "")}/rule-changes${query({ week })}`),
    enabled: Boolean(ws) && enabled,
  });
}

/** 맞는지 볼 것 숫자 = 서버 review.CountAll 그대로(오늘·탭·섹션 배지·셸이 같은 셈). 화면에서 더하지 않는다. */
export function useReviewCounts(ws: string | null) {
  return useQuery({
    queryKey: cardKeys.counts(ws ?? ""),
    queryFn: async () => (await apiFetch<{ counts: ReviewCounts }>(`${wsPath(ws ?? "")}/review-queue/counts`)).counts,
    enabled: Boolean(ws),
  });
}

/** 물어볼 것 목록 마크다운(GET …/questions/export?format=md — 본문이 JSON 이 아니라 글). */
export async function fetchQuestionsMarkdown(ws: string): Promise<string> {
  const res = await fetch(`${apiBase()}${wsPath(ws)}/questions/export?format=md`, { headers: { Accept: "text/markdown" } });
  const text = await res.text();
  if (!res.ok) { throw errorFromText(res.status, text); }
  return text;
}

/** 판정 뒤 주장 상태(모르겠음은 상태를 바꾸지 않는다 — cards.Review 와 같다). 되돌리기는 돌아갈 상태를 서버만 알아 그대로 둔다. */
export function statusAfter(verdict: Verdict, current: ReviewStatus): ReviewStatus {
  return verdict === "unsure" || verdict === "undo" ? current : verdict;
}

export interface ReviewInput {
  claimId: string;
  verdict: Verdict;
  note?: string;
  /** 고쳐서 승인: 고친 문장(verdict confirmed 만). 서버가 주장 문장을 바꾸고 원래 문장은 기록으로 남긴다 */
  text?: string;
}

type Snapshot = Array<[QueryKey, unknown]>;

/** 낙관적 갱신: 카드 상세의 주장 상태를 바꾸고, 맞는지 볼 것 목록에서 그 주장을 뺀다(모르겠음은 그대로). */
function applyOptimistic(client: QueryClient, ws: string, input: ReviewInput): Snapshot {
  const saved: Snapshot = [
    ...client.getQueriesData({ queryKey: [...cardKeys.all(ws), "detail"] }),
    ...client.getQueriesData({ queryKey: [...cardKeys.queue(ws), "tab"] }),
  ];
  client.setQueriesData<Card>({ queryKey: [...cardKeys.all(ws), "detail"] }, (card) => card && {
    ...card,
    claims: card.claims?.map((c: Claim) => (c.id === input.claimId
      ? { ...c, text: input.text?.trim() || c.text, status: statusAfter(input.verdict, c.status), undoable: changesStatus(input.verdict) }
      : c)),
  });
  if (changesStatus(input.verdict)) {
    client.setQueriesData<QueueItem[]>({ queryKey: [...cardKeys.queue(ws), "tab"] }, (items) => items?.filter((it) => it.claim?.id !== input.claimId));
  }
  return saved;
}

/** POST …/claims/{id}/review — 낙관적으로 바꾸고, 실패하면 되돌린 뒤 오류를 돌려준다. */
export function useReviewClaim(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: ReviewInput) =>
      apiFetch<Claim>(`${wsPath(ws)}/claims/${encodeURIComponent(input.claimId)}/review`, { method: "POST", json: { verdict: input.verdict, note: input.note ?? "", ...(input.text ? { text: input.text } : {}) } }),
    onMutate: async (input) => {
      await client.cancelQueries({ queryKey: cardKeys.all(ws) });
      await client.cancelQueries({ queryKey: cardKeys.queue(ws) });
      return { saved: applyOptimistic(client, ws, input) };
    },
    onError: (error, _input, context) => {
      for (const [key, data] of context?.saved ?? []) { client.setQueryData(key, data); }
      // 맞는지 볼 것 행은 낙관적으로 사라져 그 자리 오류 문구가 함께 없어지므로 화면 알림으로도 알린다
      notify(t("common.verdict.save_failed", { error: describeError(error) }), "error");
    },
    onSettled: () => invalidateReview(client, ws),
  });
}

/** POST …/cards/{id}/answer 결과: 답을 남긴 질문 카드와 그 답으로 만든 암묵지 카드(사람이 확인한 상태). */
export interface Answered {
  question: Card;
  card: Card;
}

/** 질문 카드에 받은 답 붙여넣기 → 암묵지 카드로 저장. */
export function useAnswerQuestion(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: { cardId: string; answer: string; who: string }) =>
      apiFetch<Answered>(`${wsPath(ws)}/cards/${encodeURIComponent(input.cardId)}/answer`, { method: "POST", json: { answer: input.answer, who: input.who } }),
    onSuccess: () => Promise.all([
      client.invalidateQueries({ queryKey: cardKeys.all(ws) }),
      client.invalidateQueries({ queryKey: cardKeys.queue(ws) }),
    ]),
  });
}

/** 카드 상세에서 판정한 뒤: 카드·확인 큐·맞는지 볼 것·오늘을 모두 다시 읽는다. */
function invalidateReview(client: QueryClient, ws: string) {
  return Promise.all([
    client.invalidateQueries({ queryKey: cardKeys.all(ws) }),
    client.invalidateQueries({ queryKey: cardKeys.queue(ws) }),
    client.invalidateQueries({ queryKey: cardKeys.boards(ws) }),
    client.invalidateQueries({ queryKey: cardKeys.today(ws) }),
  ]);
}

/**
 * 판단 행에서 판정한 뒤: 숫자(counts)·카드·옛 탭만 다시 읽는다. 맞는지 볼 것 목록과 오늘 카드는 그대로 두어
 * 판정한 행이 `‘…’ — …했어요 [되돌리기]` 한 줄로 그 자리에 남는다(정책 23 §4). 화면에 다시 들어오면 새로 읽힌다.
 */
function invalidateAfterJudge(client: QueryClient, ws: string) {
  return Promise.all([
    client.invalidateQueries({ queryKey: cardKeys.all(ws) }),
    client.invalidateQueries({ queryKey: cardKeys.counts(ws) }),
    client.invalidateQueries({ queryKey: [...cardKeys.queue(ws), "tab"] }),
  ]);
}

/** POST(떼기) / DELETE(되돌리기) …/claims/{id}/evidence/{evId}/detach — 주장은 남고 근거 하나만 뗀다. */
export function useDetachEvidence(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: { claimId: string; evidenceId: string; undo?: boolean }) =>
      apiFetch<Claim>(`${wsPath(ws)}/claims/${encodeURIComponent(input.claimId)}/evidence/${encodeURIComponent(input.evidenceId)}/detach`, { method: input.undo ? "DELETE" : "POST" }),
    onSettled: () => invalidateAfterJudge(client, ws),
  });
}

/** 판단 행 동작 하나를 실행(undo 면 되돌리기): verdict 는 claimIds 마다, detach 는 대상마다. 둘 다 없으면 아무것도 보내지 않는다(나중에). */
export async function runJudgeAction(ws: string, action: JudgeAction, claimIds: readonly string[], undo = false): Promise<void> {
  if (action.detach?.length) {
    for (const t of action.detach) {
      await apiFetch<Claim>(`${wsPath(ws)}/claims/${encodeURIComponent(t.claimId)}/evidence/${encodeURIComponent(t.evidenceId)}/detach`, { method: undo ? "DELETE" : "POST" });
    }
    return;
  }
  if (!action.verdict) { return; }
  for (const id of claimIds) {
    await apiFetch<Claim>(`${wsPath(ws)}/claims/${encodeURIComponent(id)}/review`, { method: "POST", json: { verdict: undo ? "undo" : action.verdict, note: undo ? "" : (action.note ?? "") } });
  }
}

/** 판단 행 동작(누르면 확인 없이 저장) — 끝나면 카드·맞는지 볼 것·오늘을 다시 읽는다. */
export function useJudgeAction(ws: string) {
  const client = useQueryClient();
  return useMutation({
    mutationFn: (input: { action: JudgeAction; claimIds: readonly string[]; undo?: boolean }) => runJudgeAction(ws, input.action, input.claimIds, input.undo),
    onSettled: () => invalidateAfterJudge(client, ws),
  });
}
