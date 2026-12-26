import { useState } from "react";
import { Button, Disclosure, EmptyState, ErrorState, ListSkeleton } from "@forgen-team/ui";
import { Navigate, useParams, useSearchParams } from "react-router-dom";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useWidth } from "@/src/shared/lib/useWidth";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { useChangeWeeks, weekHref, type ChangeWeek } from "./api";
import { weekRange, weekRepos, weekShort } from "./format";
import { WeekNoteView } from "./WeekNotePage";

/** 주 목록을 왼쪽 칸으로 둘 최소 폭 — 이보다 좁으면 목록을 노트 위로 접는다(기능 화면 묶음 칸과 같은 기준). */
const LIST_SIDE_MIN = 960;

/** 주 한 줄: 「12/21 ~ 12/27」 · 저장소 n · 커밋 n · 놓친 곳 n(위험색) · 확인 못 함 n(주의색) */
function WeekRow({ w, on, onPick }: { w: ChangeWeek; on: boolean; onPick: () => void }) {
  const t = useT();
  const missed = w.missed ?? 0;
  const unchecked = w.unchecked ?? 0;
  return (
    <li className="min-w-0">
      <AppLink to={weekHref(w.start)} aria-current={on ? "page" : undefined} onClick={onPick} title={weekRange(w, t)}
        className={cn("flex min-h-touch min-w-0 flex-wrap items-center gap-x-2 border-l-2 px-3 py-1 text-sm",
          on ? "border-accent bg-canvas-hover font-semibold text-fg" : "border-transparent text-fg-secondary hover:bg-canvas-hover hover:text-fg", focusRing)}>
        <span className="shrink-0 tabular-nums">{weekShort(w)}</span>
        <span className="mr-auto min-w-0 truncate text-xs font-normal text-fg-muted">
          {`${t("changes.note.repos", { count: weekRepos(w) })} · ${t("changes.meta.commits", { count: w.commits })}`}
        </span>
        {missed > 0 ? <span className="shrink-0 text-xs font-semibold tabular-nums text-danger">{t("changes.row.missed", { count: missed })}</span> : null}
        {unchecked > 0 ? <span className="shrink-0 text-xs font-normal tabular-nums text-warning">{t("changes.row.unchecked", { count: unchecked })}</span> : null}
      </AppLink>
    </li>
  );
}

function WeekList({ weeks, selected, onPick }: { weeks: ChangeWeek[]; selected: string; onPick: () => void }) {
  const t = useT();
  return (
    <ul aria-label={t("changes.list.weeks")} className="flex min-w-0 flex-col py-1">
      {weeks.map((w) => <WeekRow key={w.start} w={w} on={w.start === selected} onPick={onPick} />)}
    </ul>
  );
}

/**
 * 변경 기록 `/changes`·`/changes?w=YYYY-MM-DD`(2026-12-22 오너: 1주일씩 묶어 목록에서 골라 그 주만, 저장소 구분 없이 전체로):
 * 왼쪽 주 목록(최근 주 먼저), 오른쪽 그 주의 릴리즈 노트. 고르면 주소만 바뀌어 뒤로 가기가 그대로 돈다. 좁은 폭에서는 목록을 위로 접는다.
 * 예전 주소(`/changes?c=<id>`, `/changes/:id`)는 그 기록이 든 주로, 못 찾으면 가장 최근 주로 보낸다.
 */
export function ChangesPage() {
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const [open, setOpen] = useState(false);
  const { id: oldPath } = useParams();
  const [search] = useSearchParams();
  const old = oldPath ?? search.get("c") ?? undefined;
  const q = useChangeWeeks(ws);
  const [ref, width] = useWidth();
  usePageActions(null);
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  const failed = error ?? (q.data ? null : q.error);
  if (failed) { return <ErrorState onRetry={() => { void refetch(); void q.refetch(); }} description={describeError(failed)} />; }
  if (!workspace || !ws) { return <SetupEmpty to="/settings/collect" />; }
  const weeks = q.data?.weeks ?? [];
  if (old) {
    const home = weeks.find((w) => (w.items ?? []).some((c) => c.id === old));
    return <Navigate to={home ? weekHref(home.start) : "/changes"} replace />;
  }
  if (weeks.length === 0) {
    return (
      <EmptyState
        title={t("changes.empty.title")}
        description={t("changes.empty.description")}
        action={<Button asChild variant="secondary"><AppLink to="/settings/collect">{t("changes.empty.action")}</AppLink></Button>}
      />
    );
  }
  const selected = search.get("w") ?? weeks[0]!.start;
  const current = weeks.find((w) => w.start === selected);
  // 다른 주를 고르면 새 노트를 맨 위부터 읽게 한다(주소는 쿼리만 바뀌어 스크롤이 그대로 남는다)
  const pick = () => { setOpen(false); document.scrollingElement?.scrollTo?.({ top: 0 }); };
  const list = <WeekList weeks={weeks} selected={selected} onPick={pick} />;
  // 재기 전(0)은 넓은 쪽 — 첫 그림이 접힌 목록으로 깜박이지 않게
  const side = width === 0 || width >= LIST_SIDE_MIN;
  return (
    <div ref={ref} className={cn("min-w-0", side ? "grid grid-cols-[22rem_minmax(0,1fr)] gap-6" : "flex flex-col gap-4")}>
      {side ? (
        <nav aria-label={t("changes.list.title")} className="sticky top-16 max-h-[calc(100vh-5rem)] self-start overflow-y-auto border border-line bg-canvas-elevated">
          {list}
        </nav>
      ) : (
        <nav aria-label={t("changes.list.title")} className="border border-line bg-canvas-elevated px-3">
          <Disclosure open={open} onOpenChange={setOpen} title={current ? weekShort(current) : t("changes.list.title")}
            meta={t("changes.list.count", { count: weeks.length })}>
            <div className="-mx-3">{list}</div>
          </Disclosure>
        </nav>
      )}
      <div className="min-w-0"><WeekNoteView key={selected} ws={ws} start={selected} /></div>
    </div>
  );
}
