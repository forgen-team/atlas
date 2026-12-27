import { Badge, Button, EmptyState, ErrorState, ListSkeleton } from "@forgen-team/ui";
import { ApiError, describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { formatTime } from "@/src/shared/lib/format";
import { useChangeWeekNote, type NoteRepo, type WeekNote } from "./api";
import { releaseShort, shortSha, weekRange } from "./format";
import { H3, MissedSection, SettledSection } from "./NoteBreaks";
import { AddedSection, ChangedSection, RemovedSection } from "./NoteFeatures";
import { StorySummary } from "./story";

const dot = <span aria-hidden="true">·</span>;

/** 머리: 「12월 21일 ~ 12월 27일」 · 저장소 n · 커밋 n · 판정 기준 시각(작게), 그 아래 그 주 요약 서술(있으면) */
function Head({ n }: { n: WeekNote }) {
  const t = useT();
  const repos = n.repos ?? [];
  return (
    <header aria-label={t("changes.note.head")} className="flex min-w-0 flex-col gap-2">
      <div className="flex min-w-0 flex-col gap-1">
        <h2 className="min-w-0 break-words text-xl font-semibold text-fg">{weekRange(n, t)}</h2>
        <p className="flex flex-wrap items-center gap-x-2 text-sm text-fg-secondary">
          <span>{t("changes.note.repos", { count: repos.length })}</span>
          {dot}
          <span>{t("changes.meta.commits", { count: n.commits })}</span>
          {n.judgedAt ? <span className="text-xs text-fg-muted">{t("changes.note.judged_at", { time: formatTime(n.judgedAt) })}</span> : null}
        </p>
      </div>
      <StorySummary lines={n.story?.summary ?? []} stale={n.story?.stale} />
      {n.ongoing ? <p className="text-xs text-fg-muted">{t("changes.note.ongoing")}</p> : null}
    </header>
  );
}

/** 저장소 한 줄: 저장소 · 브랜치 · from..to · 커밋 n · 릴리즈 배지 */
function RepoRow({ r }: { r: NoteRepo }) {
  const t = useT();
  const releases = r.releases ?? [];
  const range = r.from ? `${shortSha(r.from)}..${shortSha(r.to)}` : shortSha(r.to);
  return (
    <li className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1 py-2 text-sm">
      <span className="font-medium text-fg">{r.repo}</span>
      {r.branch ? <span className="text-fg-secondary">{r.branch}</span> : null}
      <code className="font-mono text-fg-muted" title={r.from ? `${r.from}..${r.to}` : r.to}>{range}</code>
      {dot}
      <span className="text-fg-secondary">{t("changes.meta.commits", { count: r.commits })}</span>
      {releases.map((x) => <span key={x.kind + x.name} title={x.name}><Badge tone="informative" variant="weak">{releaseShort(x.name)}</Badge></span>)}
      {r.moreReleases ? <span className="text-fg-muted">{t("changes.head.releases_more", { count: r.moreReleases })}</span> : null}
    </li>
  );
}

/** ⑥ 저장소 */
function Repos({ list }: { list: NoteRepo[] }) {
  const t = useT();
  if (list.length === 0) { return null; }
  const title = t("changes.note.repos_title");
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-1">
      <h3 className={H3}>{title}</h3>
      <ul aria-label={title} className="flex min-w-0 flex-col divide-y divide-line-subtle">{list.map((r) => <RepoRow key={r.repo} r={r} />)}</ul>
    </section>
  );
}

/**
 * 한 주의 릴리즈 노트(`/changes?w=YYYY-MM-DD` 오른쪽): 머리 → ① 놓친 곳 → ② 새 기능 → ③ 바뀐 기능 → ④ 없어진 기능(이름 바뀜)
 * → ⑤ 함께 고쳐진 계약 변경(접힘) → ⑥ 저장소. 서술(story)이 없어도 사실만으로 다 보인다. 빈 기능 구역은 제목째 뺀다.
 */
export function WeekNoteView({ ws, start }: { ws: string; start: string }) {
  const t = useT();
  const q = useChangeWeekNote(ws, start);
  const n = q.data;
  if (q.isLoading) { return <ListSkeleton rows={6} />; }
  const missing = q.error instanceof ApiError && q.error.status === 404;
  if (q.error && !n && !missing) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  if (!n) {
    return <EmptyState title={t("changes.note.not_found")} action={<Button asChild variant="secondary"><AppLink to="/changes">{t("changes.note.latest")}</AppLink></Button>} />;
  }
  const story = n.story ?? null;
  const settled = n.settled ?? [];
  return (
    <div className="flex min-w-0 flex-col gap-8">
      <Head n={n} />
      <MissedSection missed={n.missed ?? []} unchecked={n.unchecked ?? []} settled={settled} story={story} />
      <AddedSection list={n.added ?? []} story={story} />
      <ChangedSection list={n.changed ?? []} story={story} />
      <RemovedSection list={n.removed ?? []} renamed={n.renamed ?? []} story={story} />
      <SettledSection settled={settled} />
      <Repos list={n.repos ?? []} />
    </div>
  );
}
