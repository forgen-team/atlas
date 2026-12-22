import { useState } from "react";
import { Badge, Button, Disclosure, EmptyState, ErrorState, ListSkeleton, Select } from "@wooo-jin/ui";
import { Outlet, useNavigate, useParams } from "react-router-dom";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useWidth } from "@/src/shared/lib/useWidth";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { changeHref, useChangeWeeks, type ChangeSummary, type ChangeWeek } from "./api";
import { changeTitle, releaseShort, rowTime, weekRange } from "./format";

/** 날짜 목록을 왼쪽 칸으로 둘 최소 폭 — 이보다 좁으면 목록을 상세 위로 접는다(기능 화면 묶음 칸과 같은 기준). */
const LIST_SIDE_MIN = 960;

/** 오른쪽 상세가 받는 것: 주소에 고른 기록이 없을 때 열 기록(가장 최근 것) */
export interface ChangesOutlet { latest?: string }

/** 기록 한 줄: 때 · 저장소 · 릴리즈 · 깨지는 변경 수(첫 기록은 「기준」, 실패한 기록은 위험 점) */
function Row({ c, on, onPick }: { c: ChangeSummary; on: boolean; onPick: () => void }) {
  const t = useT();
  const releases = c.releases ?? [];
  // 버전 태그가 있으면 태그를 먼저(읽히는 이름), 없으면 첫 릴리즈 브랜치
  const shown = releases.find((r) => r.kind === "tag") ?? releases[0];
  const moreReleases = releases.length - 1 + (c.moreReleases ?? 0);
  return (
    <li className="min-w-0">
      <AppLink to={changeHref(c.id)} aria-current={on ? "page" : undefined} onClick={onPick} title={changeTitle(c)}
        className={cn("flex min-h-touch min-w-0 items-center gap-2 border-l-2 px-3 py-1 text-sm",
          on ? "border-accent bg-canvas-hover font-semibold text-fg" : "border-transparent text-fg-secondary hover:bg-canvas-hover hover:text-fg", focusRing)}>
        <span className="shrink-0 text-xs font-normal tabular-nums text-fg-muted">{rowTime(c)}</span>
        <span className="mr-auto min-w-0 truncate">{c.repo}</span>
        {c.error ? <span role="img" aria-label={t("changes.row.failed")} title={c.error} className="size-2 shrink-0 rounded-full bg-danger" /> : null}
        {c.kind === "start" ? <span className="shrink-0 text-xs font-normal text-fg-muted">{t("changes.row.start")}</span> : null}
        {shown ? (
          // 좁으면 릴리즈가 먼저 줄어든다 — 저장소 이름이 끝까지 보이게
          <span className="flex min-w-0 shrink-[100] items-center gap-1 overflow-hidden" title={releases.map((r) => r.name).join("\n")}>
            <Badge tone="informative" variant="weak"><span className="block max-w-20 truncate">{releaseShort(shown.name)}</span></Badge>
            {moreReleases > 0 ? <span className="whitespace-nowrap text-xs font-normal text-fg-muted">+{moreReleases}</span> : null}
          </span>
        ) : null}
        {c.breaking > 0 ? (
          <span className="shrink-0 text-xs font-normal tabular-nums text-warning" title={t("changes.meta.breaking", { count: c.breaking })}>
            {t("changes.row.breaking", { count: c.breaking })}
          </span>
        ) : null}
      </AppLink>
    </li>
  );
}

/** 날짜 목록: 저장소 고르기(둘 이상일 때) · 주마다 기간 머리와 기록 줄(최근 것 먼저) */
function ChangeList({ weeks, repos, repo, onRepo, selected, onPick }: {
  weeks: ChangeWeek[]; repos: string[]; repo: string; onRepo: (repo: string) => void; selected?: string; onPick: () => void;
}) {
  const t = useT();
  return (
    <div className="flex min-w-0 flex-col">
      {repos.length > 1 ? (
        <div className="border-b border-line p-3">
          <Select label={t("changes.filter.repo")} value={repo} onValueChange={onRepo}
            options={[{ value: "", label: t("changes.filter.all") }, ...repos.map((r) => ({ value: r, label: r }))]} />
        </div>
      ) : null}
      {weeks.map((w) => {
        const range = weekRange(w, t);
        return (
          <section key={w.start} aria-label={range} className="flex min-w-0 flex-col py-1">
            <h3 className="px-3 pb-1 pt-2 text-xs font-semibold text-fg-secondary">{range}</h3>
            <ul aria-label={range} className="flex min-w-0 flex-col">
              {(w.items ?? []).map((c) => <Row key={c.id} c={c} on={c.id === selected} onPick={onPick} />)}
            </ul>
          </section>
        );
      })}
    </div>
  );
}

/**
 * 변경 기록 `/changes`·`/changes/:id`(2026-12-22 오너: 기본은 최신 하나, 골라서 다른 날짜를 본다): 왼쪽 날짜 목록(주마다 묶음,
 * 행마다 때 · 저장소 · 릴리즈 · 깨지는 변경 수)과 오른쪽 상세(Outlet — 주소에 고른 기록이 없으면 가장 최근 것).
 * 고르면 주소만 바뀌어 뒤로 가기가 그대로 돈다. 좁은 폭에서는 목록을 상세 위로 접는다.
 */
export function ChangesPage() {
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const [repo, setRepo] = useState("");
  const [open, setOpen] = useState(false);
  const { id } = useParams();
  const navigate = useNavigate();
  const q = useChangeWeeks(ws, repo);
  const [ref, width] = useWidth();
  usePageActions(null);
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  const failed = error ?? (q.data ? null : q.error);
  if (failed) { return <ErrorState onRetry={() => { void refetch(); void q.refetch(); }} description={describeError(failed)} />; }
  if (!workspace) { return <SetupEmpty to="/settings/collect" />; }
  const repos = q.data?.repos ?? [];
  const weeks = q.data?.weeks ?? [];
  if (repos.length === 0) {
    return (
      <EmptyState
        title={t("changes.empty.title")}
        description={t("changes.empty.description")}
        action={<Button asChild variant="secondary"><AppLink to="/settings/collect">{t("changes.empty.action")}</AppLink></Button>}
      />
    );
  }
  const picked = repos.includes(repo) ? repo : "";
  const items = weeks.flatMap((w) => w.items ?? []);
  const latest = items[0]?.id;
  const selected = id ?? latest;
  const current = items.find((c) => c.id === selected);
  // 저장소를 바꾸면 그 저장소의 가장 최근 기록으로
  const pickRepo = (r: string) => { setRepo(r); if (id) { navigate("/changes"); } };
  const list = <ChangeList weeks={weeks} repos={repos} repo={picked} onRepo={pickRepo} selected={selected} onPick={() => setOpen(false)} />;
  // 재기 전(0)은 넓은 쪽 — 첫 그림이 접힌 목록으로 깜박이지 않게
  const side = width === 0 || width >= LIST_SIDE_MIN;
  return (
    <div ref={ref} className={cn("min-w-0", side ? "grid grid-cols-[26rem_minmax(0,1fr)] gap-6" : "flex flex-col gap-4")}>
      {side ? (
        <nav aria-label={t("changes.list.title")} className="sticky top-16 max-h-[calc(100vh-5rem)] self-start overflow-y-auto border border-line bg-canvas-elevated">
          {list}
        </nav>
      ) : (
        <nav aria-label={t("changes.list.title")} className="border border-line bg-canvas-elevated px-3">
          <Disclosure open={open} onOpenChange={setOpen} title={current ? `${rowTime(current)} ${current.repo}` : t("changes.list.title")}
            meta={t("changes.list.count", { count: items.length })}>
            <div className="-mx-3">{list}</div>
          </Disclosure>
        </nav>
      )}
      <div className="min-w-0"><Outlet context={{ latest } satisfies ChangesOutlet} /></div>
    </div>
  );
}
