import { useEffect, useRef, useState } from "react";
import { Navigate, useNavigate, useParams, useSearchParams } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { ErrorState, ListSkeleton, useConfirm } from "@forgen-team/ui";
import { setupCardOf, useTodayCards } from "@/src/pages/today/api";
import { describeError } from "@/src/shared/api/client";
import type { Workspace } from "@/src/shared/api/types";
import { t as tr, useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { READ_ONLY_REASON, useReadOnly } from "@/src/shared/lib/read-only";
import { usePageActions, useScreenTitle, useScreenWidth } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { NoiseChip } from "@/src/shared/ui/NoiseChip";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { forgetThread, useDeleteThread, useThread, type Turn } from "./api";
import { AiOffBanner, useAiOff } from "./AiOffBanner";
import { AskForm } from "./AskForm";
import { TurnView, type TurnData } from "./TurnView";
import { useAskStream, type LiveTurn } from "./useAskStream";
import { useThreadActions, useUnknownAction } from "./thread-actions";

function savedTurn(t: Turn): TurnData {
  // AI 가 답을 쓰지 못한 차례(mode error): 서버가 적은 이유 한 줄을 오류로 — 다시 시도를 둔다
  const error = t.answer?.mode === "error" ? (t.answer.reason || tr("ask.error")) : undefined;
  return { question: t.question, prediction: t.prediction, pack: t.pack, coverage: t.coverage, claims: t.answer?.claims ?? [], answer: t.answer, phase: "done", cardId: t.cardId, error };
}

function liveTurn(t: LiveTurn): TurnData {
  return { ...t, answer: t.answer ?? null };
}

/**
 * `/answers?q=`: 맨 위 묻기 창(Workbench AskBar)에서 넘어온 질문을 한 번 바로 묻고 답을 그린다. 첫 답이 끝나면 그 대화 주소로 바꾼다.
 * 질문 없이 오면 기능 목록으로.
 */
function NewQuestion({ workspace }: { workspace: Workspace }) {
  const navigate = useNavigate();
  const [params] = useSearchParams();
  const { live, ask, retry } = useAskStream(workspace.id, (threadId) => navigate(`/answers/${encodeURIComponent(threadId)}`, { replace: true }));
  const off = useAiOff(workspace.id, [live?.answer]);
  usePageActions(null);
  // 맨 위 묻기 창에서 넘어온 질문(?q=)은 한 번만 바로 묻는다
  const asked = useRef(false);
  const q = params.get("q")?.trim() ?? "";
  useEffect(() => {
    if (!q || asked.current) { return; }
    // 다음 틱에 묻는다 — 개발 StrictMode 의 마운트·정리 한 바퀴가 흐름을 끊지 않게(정리에서 예약을 지운다)
    const id = setTimeout(() => { asked.current = true; void ask({ question: q }); }, 0);
    return () => clearTimeout(id);
  }, [q, ask]);
  if (!q) { return <Navigate to="/" replace />; }
  return (
    <div className="flex flex-col gap-4">
      {off ? <AiOffBanner /> : null}
      <NoiseChipBar />
      {live ? <TurnView turn={liveTurn(live)} onRetry={retry} /> : <ListSkeleton rows={3} />}
    </div>
  );
}

function NoiseChipBar() {
  return <div className="flex flex-wrap gap-2 empty:hidden"><NoiseChip /></div>;
}

/** 서버 대화 제목과 같은 꼴(공백 한 칸) — 제목이 잘렸으면(80자 넘음) 같지 않아 카드에 질문 전문이 남는다. */
const oneLine = (s: string) => s.split(/\s+/).filter(Boolean).join(" ");

/** `/answers/:threadId`: 대화 — 지난 질문과 답, 이어서 묻기. 페이지 동작은 재설계 §2-7(S/W). */
function ThreadView({ workspace, threadId }: { workspace: Workspace; threadId: string }) {
  const t = useT();
  const navigate = useNavigate();
  const readOnly = useReadOnly();
  const client = useQueryClient();
  // 지운 뒤에는 이 대화를 구독하지 않는다(QA-39) — 화면이 떠나기 전 한 번 더 그려져도 지운 thread 를 다시 부르지 않게
  const [gone, setGone] = useState(false);
  const thread = useThread(workspace.id, gone ? null : threadId);
  const remove = useDeleteThread(workspace.id);
  const confirm = useConfirm();
  // 다시 묻는 실패한 차례 — 새 답이 흐르는 동안 그 자리에 흐르는 답을 보인다(끝나면 서버가 그 자리를 새 차례로 바꿨다)
  const [retrying, setRetrying] = useState<string | null>(null);
  const { live, ask, retry, clear } = useAskStream(workspace.id, () => { clear(); setRetrying(null); }, (message) => {
    // 다른 창이 먼저 다시 묻는 중 — 안내하고 그 차례를 그대로 보이며, 대화를 다시 읽어 그쪽 답이 오면 바꿔 보인다
    setRetrying(null);
    notify(message);
    void thread.refetch();
  });
  const turns = thread.data?.turns ?? [];
  const off = useAiOff(workspace.id, [...turns.map((turn) => turn.answer), live?.answer]);
  const unknownAction = useUnknownAction();
  async function onDelete() {
    const ok = await confirm({ title: t("ask.delete.title"), description: t("ask.delete.description"), confirmLabel: t("ask.delete.confirm"), tone: "danger" });
    if (!ok) { return; }
    remove.mutate(threadId, {
      onSuccess: () => {
        setGone(true);
        notify(t("ask.delete.done"));
        navigate("/");
        // 구독을 끊은 그리기 뒤에 캐시에서 뺀다(붙어 있는 동안 빼면 쿼리를 새로 만들어 다시 부른다)
        setTimeout(() => forgetThread(client, workspace.id, threadId), 0);
      },
      onError: (err) => { notify(t("ask.delete.failed", { error: describeError(err) }), "error"); },
    });
  }
  usePageActions(useThreadActions(workspace.id, thread.data, readOnly, onDelete));
  useScreenTitle(thread.data?.title);
  if (thread.isLoading) { return <ListSkeleton rows={4} />; }
  if (thread.error) { return <ErrorState onRetry={() => void thread.refetch()} description={describeError(thread.error)} />; }
  const busy = Boolean(live && live.phase !== "done");
  return (
    <div className="flex flex-col gap-4">
      {off ? <AiOffBanner /> : null}
      {/* 다시 묻는 차례는 그 자리에서 새 답이 흐른다(서버도 같은 자리에 둔다) */}
      {turns.map((turn, i) => (live && turn.id === retrying ? <TurnView key={turn.id} turn={liveTurn(live)} onRetry={retry} /> : (
        <TurnView key={turn.id} turn={savedTurn(turn)} unknownAction={unknownAction(turn)} titled={i === 0 && oneLine(turn.question) === thread.data?.title}
          onRetry={turn.answer?.mode === "error" ? () => {
            if (busy) { return; }
            setRetrying(turn.id);
            void ask({ question: turn.question, ...(turn.prediction ? { prediction: turn.prediction } : {}), threadId, retryOf: turn.id });
          } : undefined} retryDisabled={busy} />
      )))}
      {live && !(retrying && turns.some((turn) => turn.id === retrying)) ? <TurnView turn={liveTurn(live)} onRetry={retry} /> : null}
      {readOnly ? <ReadOnlyNote>{READ_ONLY_REASON.saveCard}</ReadOnlyNote> : null}
      <AskForm busy={busy} followUp onAsk={(req) => void ask({ ...req, threadId })} />
    </div>
  );
}

/** 새 질문 화면: 첫 사용 중(서버 setup 카드)이면 공용 빈 상태. */
function NewQuestionGate({ workspace }: { workspace: Workspace }) {
  const cards = useTodayCards(workspace.id);
  if (cards.isLoading) { return <ListSkeleton rows={3} />; }
  if (setupCardOf(cards.data)) { return <SetupEmpty />; }
  return <NewQuestion workspace={workspace} />;
}

/** 답 `/answers?q=` · 대화 `/answers/:threadId` — 기능·묻기 한 화면(Workbench)의 오른쪽 칸. */
export function AskPage() {
  const { threadId } = useParams();
  useScreenWidth("split");
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  if (isLoading) { return <ListSkeleton rows={4} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (!workspace) { return <SetupEmpty />; }
  return threadId ? <ThreadView key={threadId} workspace={workspace} threadId={threadId} /> : <NewQuestionGate workspace={workspace} />;
}
