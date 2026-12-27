import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, EmptyState, ErrorState, InlineMessage, List, ListRow, ListSkeleton, Section, Sheet, Switch } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { isCollecting, useCollectNow, useCollectNowRun, useJobs, useSources, type CollectNowRun } from "@/src/shared/api/atlas";
import type { Job, Source, Workspace } from "@/src/shared/api/types";
import { t as tNow, useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { notify } from "@/src/shared/lib/notice";
import { WITEMS_REASON } from "@/src/shared/lib/read-only";
import { usePageActions, useScreenTitle, type PageAction } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { FocusIn } from "@/src/shared/ui/FocusIn";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { AddFolderForm } from "./AddFolderForm";
import { DangerZone } from "./DangerZone";
import { ExternalSourceForm } from "./ExternalSourceForm";
import { isRunning, useFullSync, type FullSyncState } from "./fullsync-api";
import { JobList } from "./JobList";
import { ago, OpenInWitems, Pipeline, StatusDot, type Step, type StepState } from "./parts";
import { isGit, SourceList } from "./SourceList";
import { useSetCollectPaused } from "./witems-link-api";

const COLLECT_KINDS = new Set(["snapshot", "pull"]);
const JOB_STATE: Record<Job["state"], StepState> = { queued: "running", running: "running", done: "done", failed: "failed" };

const NOW_STEP: Record<string, number> = { collect: 0, analyze: 1, upload: 2 };

/** Witems 전체 올리기 상태 — 공개 빌드(__WITEMS__ 꺼짐)에는 /publish/full 이 없어 부르지 않는다. */
function useWitemsSync(ws: string): FullSyncState | undefined {
  return useFullSync(ws).data;
}
const useSync: (ws: string) => FullSyncState | undefined = __WITEMS__ ? useWitemsSync : () => undefined;

/**
 * 단계 `수집 → 분석 → 올림`: 수집 = 가장 최근 스냅샷·가져오기 작업, 분석 = 그 밖의 작업, 올림 = Witems 전체 올리기.
 * 지금 모으기가 도는 동안은 그 단계가 진행 중이고 앞 단계는 끝남.
 */
export function localSteps(jobs: Job[], sync: FullSyncState | undefined, now?: CollectNowRun | null): Step[] {
  const collect = jobs.find((j) => COLLECT_KINDS.has(j.kind));
  const analyse = jobs.find((j) => !COLLECT_KINDS.has(j.kind));
  const upload: StepState = sync?.run && isRunning(sync.run) ? "running" : sync?.last ? (sync.last.ok ? "done" : "failed") : "none";
  if (now && isCollecting(now)) {
    const at = NOW_STEP[now.state] ?? 0;
    const labels = [tNow("settings.step.collect"), tNow("settings.step.analyze"), ...(__WITEMS__ ? [tNow("settings.step.upload")] : [])];
    return labels.map((label, i) => ({ label, state: i < at ? "done" : i === at ? "running" : "none" }));
  }
  const steps: Step[] = [
    { label: tNow("settings.step.collect"), state: collect ? JOB_STATE[collect.state] : "none" },
    { label: tNow("settings.step.analyze"), state: analyse ? JOB_STATE[analyse.state] : "none" },
  ];
  // 올림(Witems 로 올리기)은 사내판만 — 공개 빌드는 수집 → 분석
  return __WITEMS__ ? [...steps, { label: tNow("settings.step.upload"), state: upload }] : steps;
}

/**
 * 스위치 `맥이 이 작업 공간을 모음`(W 의 일시 중지와 같은 낱말): 끄면 매일 수집·올리기에서 빠진다.
 * Witems 구성을 따르면 일시 중지는 Witems 에서 하므로 잠근다 — 단 이미 꺼져 있으면 다시 켤 수는 있다.
 */
function PauseSwitch({ ws, sync, locked }: { ws: Workspace; sync: FullSyncState | undefined; locked: boolean }) {
  const t = useT();
  const pause = useSetCollectPaused(ws.id);
  const paused = Boolean(sync?.paused);
  const toggle = (on: boolean) => pause.mutate(!on, {
    onSuccess: () => notify(on ? t("settings.turned_on") : t("settings.paused_toast")),
    onError: (err) => notify(describeError(err), "error"),
  });
  return <Switch label={t("settings.mac_collects")} checked={!paused} disabled={!sync || pause.isPending || (locked && !paused)} onCheckedChange={toggle} />;
}

function LocalStatus({ ws, sources, jobs, sync, locked }: { ws: Workspace; sources: Source[]; jobs: Job[]; sync: FullSyncState | undefined; locked: boolean }) {
  const t = useT();
  const failed = sources.filter((s) => s.lastError);
  const last = jobs.find((j) => j.finishedAt)?.finishedAt;
  const now = useCollectNowRun(ws.id).data;
  return (
    <Section title={t("settings.status")}>
      <div className="flex flex-col gap-3">
        <Pipeline steps={localSteps(jobs, sync, now)} last={last ? ago(last) : undefined} />
        {now?.state === "failed" && now.error ? <InlineMessage tone="danger">{t("settings.collect.now_error", { error: now.error })}</InlineMessage> : null}
        {failed.length > 0 ? (
          <List aria-label={t("settings.failures")}>
            {failed.map((s) => <ListRow key={s.id} leading={<StatusDot health="warn" />} title={t("settings.collect.fetch_failed", { name: s.name })} meta={s.lastError} metaLines={2} />)}
          </List>
        ) : null}
        {__WITEMS__ ? <PauseSwitch ws={ws} sync={sync} locked={locked} /> : null}
        {jobs.length > 0 ? (
          <details>
            <summary className="cursor-pointer text-sm text-fg-secondary">{t("settings.collect.job_log", { count: jobs.length })}</summary>
            <div className="mt-2"><JobList jobs={jobs} sources={sources} /></div>
          </details>
        ) : null}
      </div>
    </Section>
  );
}

function useCollectAction(ws: Workspace | undefined): PageAction[] | null {
  const t = useT();
  const collect = useCollectNow();
  if (!ws) { return null; }
  return [{
    id: "sync", label: t("settings.collect_now"), icon: "refresh-cw",
    onSelect: () => collect.mutate([ws.id], {
      onSuccess: () => notify(t("settings.collect.started")),
      onError: (err) => notify(describeError(err), "error"),
    }),
  }];
}

/** 저장소·외부 소스 구역(S). Witems 구성을 따르는 작업 공간이면(결정 4) 더하기 버튼 대신 이유 한 줄. */
function LocalSources({ ws, sources, locked, target }: { ws: Workspace; sources: Source[]; locked: boolean; target?: string }) {
  const t = useT();
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const [folder, setFolder] = useState(false);
  const path = `/settings/collect/${encodeURIComponent(ws.id)}`;
  const git = sources.filter((s) => isGit(s));
  const ext = sources.filter((s) => !isGit(s));
  const closeExt = () => navigate(path, { replace: true });
  return (
    <>
      <Section title={t("settings.repos")} action={locked ? null : <Button size="sm" onClick={() => setFolder(true)}>{t("settings.collect.add_folder")}</Button>}>
        {__WITEMS__ && locked ? <ReadOnlyNote>{WITEMS_REASON.followWitems}<OpenInWitems target={target} /></ReadOnlyNote> : null}
        {git.length === 0 ? <p className="py-2 text-sm text-fg-muted">{t("settings.collect.no_repos")}</p> : <SourceList sources={git} workspaceId={ws.id} label={t("settings.repos")} baseEditable={!locked} />}
      </Section>
      <Section title={t("settings.ext_sources")} action={locked ? null : <Button asChild size="sm"><AppLink to={`${path}?new=1`}>{t("settings.ext_add")}</AppLink></Button>}>
        {ext.length === 0 ? <p className="py-2 text-sm text-fg-muted">{t("settings.ext_none")}</p> : <SourceList sources={ext} workspaceId={ws.id} label={t("settings.ext_sources")} />}
      </Section>
      <Sheet open={folder} onOpenChange={setFolder} title={t("settings.collect.add_folder_title")} desktop="dialog">
        <AddFolderForm workspaceId={ws.id} onDone={() => setFolder(false)} />
      </Sheet>
      <Sheet open={!locked && params.get("new") === "1"} onOpenChange={(open) => { if (!open) { closeExt(); } }} title={t("settings.ext_add")} desktop="side">
        <FocusIn><ExternalSourceForm workspaceId={ws.id} onDone={closeExt} /></FocusIn>
      </Sheet>
    </>
  );
}

function LocalWorkspace({ ws }: { ws: Workspace }) {
  const sources = useSources(ws.id);
  const jobs = useJobs(ws.id);
  const sync = useSync(ws.id);
  const locked = Boolean(sync?.planAppliedAt);
  if (sources.isLoading) { return <ListSkeleton rows={4} />; }
  if (sources.error) { return <ErrorState onRetry={() => void sources.refetch()} description={describeError(sources.error)} />; }
  const list = sources.data ?? [];
  return (
    <div className="flex w-full flex-col gap-8">
      <LocalStatus ws={ws} sources={list} jobs={jobs.data ?? []} sync={sync} locked={locked} />
      <LocalSources ws={ws} sources={list} locked={locked} target={sync?.connection.target} />
      <DangerZone workspace={ws} />
    </div>
  );
}

/** 작업 공간 수집 구성(S, ⑭): 상태 → 저장소(폴더) → 외부 소스 → 위험 구역. 페이지 동작 `지금 모으기`. */
export function LocalWorkspacePage({ id }: { id: string }) {
  const t = useT();
  const { list, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = list.find((w) => w.id === id);
  useScreenTitle(ws?.name);
  usePageActions(useCollectAction(ws));
  if (isLoading) { return <ListSkeleton rows={4} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (!ws) {
    return <EmptyState title={t("settings.ws_not_found")} action={<Button asChild><AppLink to="/settings/collect">{t("settings.back_to_collect")}</AppLink></Button>} />;
  }
  return <LocalWorkspace key={ws.id} ws={ws} />;
}
