import { useState, type FormEvent } from "react";
import { useNavigate } from "react-router-dom";
import { useQueryClient } from "@tanstack/react-query";
import { Button, EmptyState, ErrorState, InlineMessage, List, ListRow, ListSkeleton, Section, Switch, TextField, useToast } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { notify } from "@/src/shared/lib/notice";
import { READ_ONLY_REASON } from "@/src/shared/lib/read-only";
import { usePageActions, useScreenTitle } from "@/src/shared/lib/screen-chrome";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { restorePlanWorkspace, useCollection, usePausePlanWorkspace, useRemovePlanWorkspace, useSavePlanWorkspace, type CollectionState, type Inventory, type PlanWorkspace } from "./collect-plan-api";
import { CollectNowW } from "./CollectNowW";
import { draftFrom, suggestBitbucket, toPlanInput, validateDraft, type PlanDraft } from "./collect-plan-form";
import { ago, Pipeline, StatusDot } from "./parts";
import { appliedLine, planProblems, planSteps, runLine } from "./plan-status";
import { PlanSourcesSection } from "./PlanSources";
import { RepoPicker } from "./RepoPicker";

const wsPath = (id: string) => `/settings/collect/${encodeURIComponent(id)}`;

/** `상태`: 단계 `수집 → 분석 → 올림` + 적용 결과 + 실패 행 + [지금 모으기] + 스위치 `맥이 이 작업 공간을 모음`(일시 중지/다시 켜기). */
function PlanStatus({ ws, check }: { ws: PlanWorkspace; check: CollectionState["requestCheck"] }) {
  const t = useT();
  const pause = usePausePlanWorkspace(ws.id);
  const problems = planProblems(ws);
  const toggle = (on: boolean) => pause.mutate(!on, {
    onSuccess: () => notify(on ? t("settings.turned_on") : t("settings.paused_toast")),
    onError: (err) => notify(describeError(err), "error"),
  });
  return (
    <Section title={t("settings.status")}>
      <div className="flex flex-col gap-3">
        <Pipeline steps={planSteps(ws.run)} last={ws.run ? ago(ws.run.at) : undefined} />
        <p className="text-sm text-fg-secondary">{ws.applied ? appliedLine(ws.applied) : t("settings.plan.not_received")}{ws.run ? ` · ${runLine(ws.run)}` : ""}</p>
        {problems.length > 0 ? (
          <List aria-label={t("settings.failures")}>
            {problems.map((p) => <ListRow key={p} leading={<StatusDot health="warn" />} title={p} metaLines="all" />)}
          </List>
        ) : null}
        <CollectNowW workspaces={[ws]} check={check} />
        <Switch label={t("settings.mac_collects")} checked={!ws.paused} disabled={pause.isPending} onCheckedChange={toggle} />
      </div>
    </Section>
  );
}

/** 위험 구역(W): 영구 삭제는 맥에서만 — 이유 한 줄 + [구성에서 빼기](확인 창 없이, 토스트 [되돌리기]). */
function PlanDangerZone({ ws }: { ws: PlanWorkspace }) {
  const t = useT();
  const remove = useRemovePlanWorkspace(ws.id);
  const navigate = useNavigate();
  const toast = useToast();
  const client = useQueryClient();
  const undo = () => {
    restorePlanWorkspace(client, ws).then(() => notify(t("settings.collect.restored", { name: ws.name })), (err: unknown) => notify(describeError(err), "error"));
  };
  const run = () => remove.mutate(undefined, {
    onSuccess: () => { navigate("/settings/collect", { replace: true }); toast.undo(t("settings.collect.removed", { name: ws.name }), undo); },
    onError: (err) => notify(describeError(err), "error"),
  });
  return (
    <section aria-labelledby="danger-heading" className="flex flex-col gap-3 border-t border-line pt-6">
      <h2 id="danger-heading" className="text-base text-danger">{t("settings.danger_zone")}</h2>
      <ReadOnlyNote>{READ_ONLY_REASON.deleteData}</ReadOnlyNote>
      <div><Button disabled={remove.isPending} onClick={run}>{t("settings.collect.remove")}</Button></div>
    </section>
  );
}

function PlanEditor({ ws, inventory }: { ws: PlanWorkspace; inventory: Inventory | null }) {
  const t = useT();
  const [draft, setDraft] = useState<PlanDraft>(() => draftFrom(ws));
  const [errors, setErrors] = useState<Record<string, string>>({});
  const save = useSavePlanWorkspace(ws.id);
  const suggestion = suggestBitbucket(draft.repos, inventory?.repos ?? []);
  const patch = (next: Partial<PlanDraft>) => setDraft((d) => ({ ...d, ...next }));
  function submit(event: FormEvent) {
    event.preventDefault();
    const found = validateDraft(draft);
    setErrors(found);
    if (Object.keys(found).length > 0) { return; }
    save.mutate(toPlanInput(draft), { onSuccess: () => notify(t("settings.plan.saved")) });
  }
  const sourceError = Object.entries(errors).find(([k]) => k.includes("."))?.[1];
  return (
    <form onSubmit={submit} noValidate aria-label={t("settings.collect.plan_form", { name: ws.name })} className="flex flex-col gap-8">
      <TextField label={t("settings.name")} value={draft.name} onValueChange={({ value }) => patch({ name: value })} errorMessage={errors.name} invalid={!!errors.name} />
      <Section title={t("settings.repos")} description={t("settings.repos_picked", { reported: inventory?.repos.length ?? 0, picked: draft.repos.length })}>
        <RepoPicker inventory={inventory} repos={draft.repos} setRepos={(repos) => patch({ repos })}
          bases={draft.repoBases} setBase={(path, branch) => patch({ repoBases: { ...draft.repoBases, [path]: branch } })} />
      </Section>
      <PlanSourcesSection wsPath={wsPath(ws.id)} draft={draft} suggestion={suggestion} setSource={(kind, s) => patch({ sources: { ...draft.sources, [kind]: s } })} />
      {sourceError ? <InlineMessage tone="danger">{t("settings.collect.ext_error", { error: sourceError })}</InlineMessage> : null}
      {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
      <div><Button type="submit" variant="primary" disabled={save.isPending}>{save.isPending ? t("settings.saving") : t("settings.plan.save")}</Button></div>
    </form>
  );
}

/** 작업 공간 수집 구성(W, ⑭): 상태 → 저장소 → 외부 소스 → [구성 저장] → 위험 구역. 이 화면은 W 에서 쓰기 가능하다(재설계 §2-6). */
export function PlanWorkspacePage({ id }: { id: string }) {
  const t = useT();
  const state = useCollection();
  const list = state.data?.workspaces ?? [];
  // 오늘 화면 등은 서버 사본 id 로 올 수도 있다 — 구성 id 가 없으면 그 사본을 이어받은 구성을 연다.
  const ws = list.find((w) => w.id === id) ?? list.find((w) => w.workspaceId === id);
  useScreenTitle(ws?.name);
  usePageActions(null);
  if (state.isLoading) { return <ListSkeleton rows={4} />; }
  if (state.error || !state.data) { return <ErrorState onRetry={() => void state.refetch()} description={describeError(state.error)} />; }
  if (!ws) {
    return <EmptyState title={t("settings.ws_not_found")} action={<Button asChild><AppLink to="/settings/collect">{t("settings.back_to_collect")}</AppLink></Button>} />;
  }
  return (
    <div className="flex w-full flex-col gap-8">
      <PlanStatus ws={ws} check={state.data.requestCheck} />
      <PlanEditor key={ws.id} ws={ws} inventory={state.data.inventory} />
      <PlanDangerZone ws={ws} />
    </div>
  );
}
