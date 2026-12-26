import { ErrorState, List, ListRow, ListSkeleton } from "@forgen-team/ui";
import { Navigate, useLocation, useNavigate } from "react-router-dom";
import { describeError } from "@/src/shared/api/client";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { formatTime } from "@/src/shared/lib/format";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { useAskThreads, type AskThread, type TurnState } from "./api";
import { AskForm } from "./AskForm";

export const runHref = (id: string, threadId?: string) => `/impact/runs/${encodeURIComponent(id)}${threadId ? `?thread=${encodeURIComponent(threadId)}` : ""}`;
export const threadHref = (id: string) => `/impact/threads/${encodeURIComponent(id)}`;

export const TURN_STATE: Record<TurnState, MessageKey> = {
  finding: "impact.state.finding", analyzing: "impact.state.analyzing", mac: "impact.state.mac",
  answering: "impact.state.answering", done: "impact.state.done", failed: "impact.state.failed",
};

/** 최근 질문(최근 것 먼저) — 제목은 첫 질문, 보조 줄은 상태 · 이어 물은 수 · 시각. 없으면 한 줄. */
function RecentThreads({ ws }: { ws: string }) {
  const threads = useAskThreads(ws);
  const t = useT();
  const title = t("impact.recent.title");
  const list = threads.data ?? [];
  const meta = (th: AskThread) => [
    th.lastState === "done" && th.lastStatus === "no_code" ? t("impact.recent.no_code") : th.lastState === "done" && th.lastStatus === "unread" ? t("impact.recent.unread") : th.lastState ? t(TURN_STATE[th.lastState]) : "",
    th.turnCount > 1 ? t("impact.recent.turns", { count: th.turnCount }) : "",
    formatTime(th.updatedAt),
  ].filter(Boolean).join(" · ");
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h2 className="text-base font-medium text-fg">{title}</h2>
      {threads.isLoading ? <ListSkeleton rows={3} />
        : threads.error && !threads.data ? <ErrorState description={describeError(threads.error)} onRetry={() => void threads.refetch()} />
          : list.length === 0 ? <p className="text-sm text-fg-muted">{t("impact.recent.none")}</p> : (
            <List aria-label={title}>
              {list.map((th) => <ListRow key={th.id} title={th.title} metaLines={2} href={threadHref(th.id)} meta={meta(th)} tone={th.lastState === "failed" ? "danger" : undefined} />)}
            </List>
          )}
    </section>
  );
}

/**
 * 변경 영향 `/impact`(2026-12-09 오너: 자연어로 묻는 변경 영향): 질문 한 칸 + 선택으로 PR·브랜치 붙이기 + 내 예상 먼저 쓰기 → 묻기,
 * 그 아래 최근 질문. 물으면 그 질문의 스레드 `/impact/threads/:id` 로 간다. 옛 주소 `/impact?run=` 은 결과 주소로 넘긴다.
 */
export function ImpactPage() {
  const { search } = useLocation();
  const navigate = useNavigate();
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  usePageActions(null);
  const old = new URLSearchParams(search).get("run");
  if (old) { return <Navigate to={runHref(old)} replace />; }
  if (isLoading) { return <ListSkeleton rows={4} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (!ws) { return <SetupEmpty to="/settings/collect" />; }
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <section aria-label={t("impact.page.input")} className="flex min-w-0 flex-col gap-3 border border-line bg-canvas-elevated p-4 md:p-6">
        <h2 className="text-base font-medium text-fg">{t("impact.page.input")}</h2>
        <AskForm ws={ws} onAsked={(turn) => navigate(threadHref(turn.threadId))} />
      </section>
      <RecentThreads ws={ws} />
    </div>
  );
}
