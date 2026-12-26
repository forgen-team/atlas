import { useSearchParams } from "react-router-dom";
import { Button, ErrorState, List, ListRow, ListSkeleton, Section } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { useCollectNow, useJobs, useSources } from "@/src/shared/api/atlas";
import type { Workspace } from "@/src/shared/api/types";
import { AppLink } from "@/src/shared/lib/AppLink";
import { notify } from "@/src/shared/lib/notice";
import { WITEMS_REASON } from "@/src/shared/lib/read-only";
import { usePageActions, type PageAction } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { useAppMode } from "@/src/shared/api/app-mode";
import { useCollection } from "./collect-plan-api";
import { CollectNowW } from "./CollectNowW";
import { useStartFullSyncMany } from "./fullsync-api";
import { MacSection } from "./MacSection";
import { NewWorkspace } from "./NewWorkspace";
import { ago, OpenInWitems, StatusDot, type Health } from "./parts";
import { planHealth, planMeta } from "./plan-status";
import { isGit } from "./SourceList";
import { useWitemsLink, WitemsLinkSection, type WitemsLink } from "./WitemsLinkSection";

const wsHref = (id: string) => `/settings/collect/${encodeURIComponent(id)}`;
function NewButton() {
  const t = useT();
  return <Button asChild size="sm"><AppLink to="/settings/collect?new=1">{t("settings.new_workspace")}</AppLink></Button>;
}

function NoWorkspaces() {
  const t = useT();
  return <p className="py-2 text-sm text-fg-muted">{t("settings.no_workspaces")}</p>;
}

const NOT_LINKED: WitemsLink = { loading: false, linked: false };
/** 공개 빌드(__WITEMS__ 꺼짐)에는 Witems 연결이 없다 — /v1/workspaces/{ws}/publish/full 도 부르지 않는다. */
const useLink: (ws: string | null) => WitemsLink = __WITEMS__ ? useWitemsLink : () => NOT_LINKED;
/** 공개 빌드에는 `Witems 로 올리기` 가 없다 — 훅을 부르지 않아 /publish/full 경로가 번들에 남지 않게(make check-public). */
const usePublishMany: () => ReturnType<typeof useStartFullSyncMany> | null = __WITEMS__ ? useStartFullSyncMany : () => null;

/** W: `맥` → `작업 공간`(수집 구성). 쓰기는 본문 구역 안이라 페이지 동작은 없다(재설계 §2-7). */
function WitemsCollect() {
  const t = useT();
  usePageActions(null);
  const state = useCollection();
  if (state.isLoading) { return <ListSkeleton rows={4} />; }
  if (state.error || !state.data) { return <ErrorState onRetry={() => void state.refetch()} description={describeError(state.error)} />; }
  const { workspaces } = state.data;
  return (
    <div className="flex w-full flex-col gap-8">
      <MacSection report={state.data} />
      <Section title={t("settings.workspaces")} action={<NewButton />}>
        {workspaces.length === 0 ? <NoWorkspaces /> : (
          <div className="flex flex-col gap-3">
            <CollectNowW workspaces={workspaces} check={state.data.requestCheck} />
            <List aria-label={t("settings.workspaces")}>
              {workspaces.map((w) => <ListRow key={w.id} href={wsHref(w.id)} leading={<StatusDot health={planHealth(w)} />} title={w.name} meta={planMeta(w)} />)}
            </List>
          </div>
        )}
      </Section>
    </div>
  );
}

/** S 작업 공간 행: `저장소 n · 마지막 수집 … · 정상/실패 n`. */
function LocalRow({ ws }: { ws: Workspace }) {
  const t = useT();
  const sources = useSources(ws.id).data ?? [];
  const jobs = useJobs(ws.id).data ?? [];
  const failed = sources.filter((s) => s.lastError).length;
  const last = jobs.find((j) => j.finishedAt)?.finishedAt;
  const health: Health = failed > 0 ? "warn" : last ? "ok" : "idle";
  const meta = t("settings.ws_meta", { repos: sources.filter((s) => isGit(s)).length, last: last ? ago(last) : t("settings.not_yet"), state: failed > 0 ? t("settings.failed_n", { count: failed }) : t("settings.ok") });
  return <ListRow href={wsHref(ws.id)} leading={<StatusDot health={health} />} title={ws.name} meta={meta} />;
}

/** S 페이지 동작: `지금 모으기`(refresh) · `Witems 로 올리기`(연결돼 있을 때만 — 못 하는 동작은 목록에서 뺀다). */
function useLocalActions(list: Workspace[], link: WitemsLink): PageAction[] | null {
  const t = useT();
  const collect = useCollectNow();
  const publish = usePublishMany();
  const ids = list.map((w) => w.id);
  if (ids.length === 0) { return null; }
  const fail = (err: unknown) => notify(describeError(err), "error");
  const actions: PageAction[] = [{
    id: "sync", label: t("settings.collect_now"), icon: "refresh-cw",
    onSelect: () => collect.mutate(ids, { onSuccess: (n) => notify(t("settings.collect.started_n", { count: n })), onError: fail }),
  }];
  if (__WITEMS__ && publish && link.linked) {
    actions.push({ id: "publish", label: t("settings.collect.publish"), icon: "upload-cloud", kind: "more", onSelect: () => publish.mutate(ids, { onSuccess: () => notify(t("settings.collect.publishing")), onError: fail }) });
  }
  return actions;
}

/** S: `Witems 연결` → `작업 공간`. Witems 와 연결돼 있으면 작업 공간 구성은 Witems 가 정한다(결정 4). */
function LocalCollect() {
  const t = useT();
  const { list, isLoading, error, refetch } = useCurrentWorkspace();
  const link = useLink(list[0]?.id ?? null);
  usePageActions(useLocalActions(list, link));
  if (isLoading) { return <ListSkeleton rows={4} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  return (
    <div className="flex w-full flex-col gap-8">
      {__WITEMS__ ? <WitemsLinkSection link={link} /> : null}
      <Section title={t("settings.workspaces")} action={link.linked ? null : <NewButton />}>
        {__WITEMS__ && link.linked ? <ReadOnlyNote>{WITEMS_REASON.followWitems}<OpenInWitems target={link.target} /></ReadOnlyNote> : null}
        {list.length === 0 ? <NoWorkspaces /> : <List aria-label={t("settings.workspaces")}>{list.map((w) => <LocalRow key={w.id} ws={w} />)}</List>}
      </Section>
    </div>
  );
}

/**
 * 설정 › 수집 `/settings/collect`(⑬, 재설계 §3-6). W 는 맥 연결 + 수집 구성, S 는 Witems 연결 + 이 맥의 작업 공간.
 * `?new=1` = 새 작업 공간. 모드를 읽기 전에는 어느 쪽 API 도 부르지 않는다.
 */
export function CollectPage() {
  const [params] = useSearchParams();
  const mode = useAppMode();
  if (mode.isLoading) { return <ListSkeleton rows={4} />; }
  const witems = __WITEMS__ && mode.data?.mode === "witems";
  if (params.get("new") === "1") { return <NewWorkspace plan={witems} />; }
  return __WITEMS__ && witems ? <WitemsCollect /> : <LocalCollect />;
}
