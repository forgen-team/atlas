import { useState, type ReactNode } from "react";
import { Button, EmptyState, ErrorState, InlineMessage, ListSkeleton } from "@wooo-jin/ui";
import { useParams } from "react-router-dom";
import { useImpactRun } from "@/src/pages/code/impact/api";
import { ResultView } from "@/src/pages/code/impact/ResultView";
import { featureHref } from "@/src/pages/features/api";
import { ByFeature } from "@/src/pages/impact/ByFeature";
import { runHref } from "@/src/pages/impact/ImpactPage";
import { ApiError, describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { formatTime } from "@/src/shared/lib/format";
import { usePageActions, useScreenTitle } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { useChange, type Change, type ChangeCommit, type ChangeFeature, type ChangedFeature } from "./api";
import { changeTitle, fileName, shortSha } from "./format";

/** 바뀐 기능 줄마다 보이는 파일 수 — 나머지는 'n개 더' */
const SHOWN_FILES = 3;
/** 처음 보이는 커밋 수 */
const SHOWN_COMMITS = 10;
/** 바뀐 기능 묶음마다 처음 보이는 수 — 영향 구역이 첫 화면에서 밀려나지 않게 */
const SHOWN_FEATURES = 8;
/** 영향 받는 기능 카드 처음 보이는 수 */
const SHOWN_AFFECTED = 6;

const LINK = cn("inline-flex min-h-touch items-center text-sm text-accent-text underline-offset-2 hover:underline", focusRing);
const H2 = "text-base font-medium text-fg";
const H3 = "text-sm font-medium text-fg-secondary";

/** ① 요약 띠: prev..commit · 커밋 시각 (커밋 수는 아래 커밋 머리가 말한다) */
function Summary({ c }: { c: Change }) {
  const t = useT();
  const range = c.prevCommit ? `${shortSha(c.prevCommit)}..${shortSha(c.commit)}` : shortSha(c.commit);
  return (
    <p aria-label={t("changes.summary.title")} className="flex flex-wrap items-center gap-x-2 text-sm text-fg-secondary">
      <code className="font-mono text-fg" title={c.prevCommit ? `${c.prevCommit}..${c.commit}` : c.commit}>{range}</code>
      <span aria-hidden="true">·</span>
      <span>{formatTime(c.committedAt || c.recordedAt)}</span>
    </p>
  );
}

/**
 * 묶음 하나: 앞 SHOWN_FEATURES 개 + 「n개 더」. title 이 없으면(묶음이 하나뿐) 소머리 없이 목록만.
 * cols: 넓은 폭에서 목록 전체가 「이름 | 파일」 두 칸 격자 — 파일 이름이 줄마다 같은 x 에서 시작한다(좁으면 흘려 쓴다).
 */
function FeatureGroup({ title, items, cols }: { title?: string; items: ReactNode[]; cols?: boolean }) {
  const t = useT();
  const [all, setAll] = useState(false);
  const rest = items.length - SHOWN_FEATURES;
  return (
    <div className="flex min-w-0 flex-col gap-1">
      {title ? <h3 className={H3}>{title}</h3> : null}
      <ul className={cn("flex min-w-0 flex-col", cols && "md:grid md:grid-cols-[max-content_minmax(0,1fr)] md:gap-x-4")}>{all ? items : items.slice(0, SHOWN_FEATURES)}</ul>
      {/* 「n개 더」 글자를 목록 글자 왼쪽 끝에 — 공용 Button 안쪽 여백만큼 바깥 틀을 당긴다 */}
      {rest > 0 ? (
        <div className="-ml-3">
          <Button type="button" size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll((v) => !v)}>
            {all ? t("impact.features.less") : t("changes.features.more", { count: rest })}
          </Button>
        </div>
      ) : null}
    </div>
  );
}

function Files({ files }: { files: string[] }) {
  const t = useT();
  if (files.length === 0) { return null; }
  const rest = files.slice(SHOWN_FILES);
  return (
    <span className="min-w-0 text-sm text-fg-muted">
      {files.slice(0, SHOWN_FILES).map((f, i) => <span key={f} title={f}>{i > 0 ? ", " : ""}{fileName(f)}</span>)}
      {rest.length > 0 ? <span title={rest.join("\n")}>{` · ${t("changes.files.more", { count: rest.length })}`}</span> : null}
    </span>
  );
}

/** ② 바뀐 기능: 추가 · 삭제 · 바뀜(바뀐 파일). 빈 묶음은 머리도 없다. */
function ChangedFeatures({ c }: { c: Change }) {
  const t = useT();
  const added: ChangeFeature[] = c.features?.added ?? [];
  const removed: ChangeFeature[] = c.features?.removed ?? [];
  const changed: ChangedFeature[] = c.features?.changed ?? [];
  const title = t("changes.features.title");
  const total = added.length + removed.length + changed.length;
  // 묶음이 하나뿐이면 소머리(「바뀜 21」)는 제목을 되풀이할 뿐 — 건수는 제목 옆에
  const several = [added, removed, changed].filter((l) => l.length > 0).length > 1;
  const head = (key: "changes.features.added" | "changes.features.removed" | "changes.features.changed", n: number) => (several ? `${t(key)} ${n}` : undefined);
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-3">
      <h2 className={H2}>{title}{total > 0 ? <span className="ml-2 text-sm font-normal text-fg-muted tabular-nums">{total}</span> : null}</h2>
      {total === 0 ? <p className="text-sm text-fg-muted">{t("changes.features.none")}</p> : null}
      {added.length > 0 ? (
        <FeatureGroup title={head("changes.features.added", added.length)} items={added.map((f) => <li key={f.id}><AppLink to={featureHref(f.id)} className={LINK}>{f.name}</AppLink></li>)} />
      ) : null}
      {removed.length > 0 ? (
        <FeatureGroup title={head("changes.features.removed", removed.length)} items={removed.map((f) => <li key={f.id} className="flex min-h-touch items-center text-sm text-fg">{f.name}</li>)} />
      ) : null}
      {changed.length > 0 ? (
        <FeatureGroup cols title={head("changes.features.changed", changed.length)} items={changed.map((f) => (
          <li key={f.id} className="flex min-w-0 flex-wrap items-center gap-x-3 md:col-span-full md:grid md:grid-cols-subgrid">
            <AppLink to={featureHref(f.id)} className={LINK}>{f.name}</AppLink>
            <Files files={f.files ?? []} />
          </li>
        ))} />
      ) : null}
    </section>
  );
}

/** ③ 영향 받는 기능: 변경 영향 결과 화면과 같은 방식(끝났고 코드 변경이 있으면 기능별, 아니면 결과 상태). */
function Affected({ ws, runId, changedIds }: { ws: string; runId: string; changedIds: ReadonlySet<string> }) {
  const t = useT();
  const q = useImpactRun(ws, runId);
  const run = q.data;
  const title = t("changes.impact.title");
  const full = <div><AppLink to={runHref(runId)} className={LINK}>{t("changes.impact.full")}</AppLink></div>;
  if (q.isLoading) { return <ListSkeleton rows={3} />; }
  if (!run) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  if (run.state === "done" && run.graph && !run.graph.noCodeChange) {
    // 기능별 영향(ByFeature)이 이 구역의 머리를 그린다
    return <div className="flex min-w-0 flex-col gap-2"><ByFeature ws={ws} graph={run.graph} title={title} limit={SHOWN_AFFECTED} changedIds={changedIds} changedLabel={t("changes.impact.changed")} />{full}</div>;
  }
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h2 className={H2}>{title}</h2>
      <ResultView ws={ws} runId={runId} />
      {full}
    </section>
  );
}

function CommitRow({ c }: { c: ChangeCommit }) {
  return (
    <li className="flex min-w-0 flex-wrap items-baseline gap-x-2 py-2 text-sm">
      <code className="font-mono text-fg-muted" title={c.sha}>{shortSha(c.sha)}</code>
      <span className="min-w-0 break-words text-fg">{c.subject}</span>
      <span className="text-fg-muted">{[c.author, formatTime(c.at)].filter(Boolean).join(" · ")}</span>
    </li>
  );
}

/** ④ 커밋: 짧은 sha · 제목 · 작성자 · 시각. 10개 넘으면 'n개 더'로 펼친다. */
function Commits({ list }: { list: ChangeCommit[] }) {
  const t = useT();
  const [all, setAll] = useState(false);
  if (list.length === 0) { return null; }
  const title = t("changes.commits.title");
  const rest = list.length - SHOWN_COMMITS;
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h2 className={H2}>{title}<span className="ml-2 text-sm font-normal text-fg-muted tabular-nums">{list.length}</span></h2>
      <ul aria-label={title} className="flex min-w-0 flex-col divide-y divide-line-subtle">
        {(all ? list : list.slice(0, SHOWN_COMMITS)).map((c) => <CommitRow key={c.sha} c={c} />)}
      </ul>
      {rest > 0 && !all ? <div className="-ml-3"><Button type="button" size="sm" variant="ghost" onClick={() => setAll(true)}>{t("changes.commits.more", { count: rest })}</Button></div> : null}
    </section>
  );
}

/**
 * 변경 기록 하나 `/changes/:id`: 요약 띠 → 바뀐 기능 → 영향 받는 기능 → 커밋.
 * 첫 기록(kind start)은 비교할 이전 기록이 없어 바뀐 기능·영향 대신 한 줄.
 */
export function ChangePage() {
  const { id = "" } = useParams();
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? "";
  const q = useChange(ws || null, id);
  const c = q.data;
  useScreenTitle(c ? changeTitle(c) : null);
  usePageActions(null);
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  // 없는 기록(지워졌거나 잘못된 주소)은 다시 시도해도 같다 — 목록으로 돌려보낸다
  const missing = q.error instanceof ApiError && q.error.status === 404;
  if (q.error && !c && !missing) { return <ErrorState onRetry={() => void q.refetch()} description={describeError(q.error)} />; }
  if (!c) {
    return <EmptyState title={t("changes.not_found")} action={<Button asChild variant="secondary"><AppLink to="/changes">{t("app.section.changes")}</AppLink></Button>} />;
  }
  return (
    <div className="flex min-w-0 flex-col gap-6">
      <Summary c={c} />
      {c.error ? <InlineMessage tone="danger">{c.error}</InlineMessage> : null}
      {c.kind === "start" ? <p className="text-sm text-fg-secondary">{t("changes.start")}</p> : (
        <>
          <ChangedFeatures c={c} />
          {c.impactRunId ? <Affected ws={ws} runId={c.impactRunId} changedIds={new Set([...(c.features?.added ?? []), ...(c.features?.changed ?? [])].map((f) => f.id))} /> : (
            <section aria-label={t("changes.impact.title")} className="flex min-w-0 flex-col gap-2">
              <h2 className={H2}>{t("changes.impact.title")}</h2>
              <p className="text-sm text-fg-muted">{t("changes.impact.none")}</p>
            </section>
          )}
        </>
      )}
      <Commits list={c.commits ?? []} />
    </div>
  );
}
