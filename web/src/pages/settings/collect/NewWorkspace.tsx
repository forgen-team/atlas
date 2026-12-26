import { useState, type FormEvent } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Button, ErrorState, InlineMessage, List, ListRow, ListSkeleton, Section, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useCreateWorkspaceWithFolders } from "@/src/shared/api/atlas";
import { t, useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { usePageActions, useScreenTitle } from "@/src/shared/lib/screen-chrome";
import { chooseWorkspace } from "@/src/shared/lib/workspace";
import { useFullCopies } from "@/src/shared/api/app-mode";
import { useCollection, useCreatePlanWorkspace, useCreatePlanWorkspaceWithRepos, type CollectionState, type PlanKind } from "./collect-plan-api";
import { suggestBitbucket, toPlanInput, validateDraft, type PlanDraft, type SourceDraft } from "./collect-plan-form";
import { ago } from "./parts";
import { PlanSourceChecks } from "./PlanSources";
import { RepoPicker } from "./RepoPicker";

/** 저장·취소 뒤 돌아갈 곳: 들어온 화면(오늘 첫 사용 등)이 있으면 거기, 없으면 수집. */
function useLeave() {
  const navigate = useNavigate();
  const location = useLocation();
  return (to?: string) => {
    if (to) { navigate(to, { replace: true }); return; }
    if (location.key !== "default") { navigate(-1); return; }
    navigate("/settings/collect", { replace: true });
  };
}

function emptyDraft(): PlanDraft {
  const off: SourceDraft = { on: false, fields: {}, rest: {} };
  const sources = { "jira-claude": off, "confluence-claude": off, "slack-claude": off, "notion-claude": off, "bitbucket-claude": off, "github-gh": off } as Record<PlanKind, SourceDraft>;
  return { name: "", repos: [], repoBases: {}, sources };
}

function FormButtons({ busy, onCancel }: { busy: boolean; onCancel: () => void }) {
  const t = useT();
  return (
    <div className="flex gap-2">
      <Button type="submit" variant="primary" disabled={busy}>{busy ? t("settings.saving") : t("settings.plan.save")}</Button>
      <Button onClick={onCancel}>{t("settings.cancel")}</Button>
    </div>
  );
}

/** `있는 서버 사본 이어받기`(접기): 맥이 이미 올린 사본 중 구성에 없는 것 — 누르면 그 사본의 저장소·소스로 구성을 만든다. */
function InheritCopies({ taken, onMade }: { taken: string[]; onMade: (id: string, name: string) => void }) {
  const t = useT();
  const copies = useFullCopies(true);
  const create = useCreatePlanWorkspace();
  const names = new Set(taken.map((n) => n.toLowerCase()));
  const open = (copies.data ?? []).filter((c) => !names.has(c.workspace.toLowerCase()));
  if (open.length === 0) { return null; }
  return (
    <details className="flex flex-col gap-2">
      <summary className="cursor-pointer text-sm font-medium text-fg">{t("settings.collect.inherit")}</summary>
      <List aria-label={t("settings.collect.server_copies")}>
        {open.map((c) => (
          <ListRow key={c.workspaceId} title={c.workspace} meta={t("settings.collect.copy_meta", { ago: ago(c.receivedAt), size: (c.size / (1 << 20)).toFixed(0) })}
            trailing={<Button size="sm" disabled={create.isPending} onClick={() => create.mutate(c.workspace, { onSuccess: (ws) => onMade(ws.id, ws.name) })}>{t("settings.collect.take_over")}</Button>} />
        ))}
      </List>
      {create.error ? <InlineMessage tone="danger">{describeError(create.error)}</InlineMessage> : null}
    </details>
  );
}

function PlanForm({ state }: { state: CollectionState }) {
  const t = useT();
  const [draft, setDraft] = useState<PlanDraft>(emptyDraft);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const create = useCreatePlanWorkspaceWithRepos();
  const leave = useLeave();
  const suggestion = suggestBitbucket(draft.repos, state.inventory?.repos ?? []);
  const patch = (next: Partial<PlanDraft>) => setDraft((d) => ({ ...d, ...next }));
  function submit(event: FormEvent) {
    event.preventDefault();
    const found = validateDraft(draft);
    if (draft.repos.length === 0) { found.repos = t("settings.collect.err.pick_repo"); }
    setErrors(found);
    if (Object.keys(found).length > 0) { return; }
    create.mutate(toPlanInput(draft), { onSuccess: () => { notify(t("settings.plan.saved")); leave(); } });
  }
  const reported = state.inventory?.repos.length ?? 0;
  return (
    <form onSubmit={submit} noValidate aria-label={t("settings.new_workspace")} className="flex flex-col gap-8">
      <TextField label={t("settings.name")} placeholder={t("settings.collect.name_placeholder")} value={draft.name} onValueChange={({ value }) => patch({ name: value })} errorMessage={errors.name} invalid={!!errors.name} />
      <Section title={t("settings.repos")} description={t("settings.repos_picked", { reported, picked: draft.repos.length })}>
        <RepoPicker inventory={state.inventory} repos={draft.repos} setRepos={(repos) => patch({ repos })} />
        {errors.repos ? <p className="text-xs text-danger">{errors.repos}</p> : null}
      </Section>
      <PlanSourceChecks draft={draft} errors={errors} suggestion={suggestion} setSource={(kind, s) => patch({ sources: { ...draft.sources, [kind]: s } })} />
      <InheritCopies taken={state.workspaces.map((w) => w.name)} onMade={(id, name) => { notify(t("settings.collect.taken_over", { name })); leave(`/settings/collect/${encodeURIComponent(id)}`); }} />
      {create.error ? <InlineMessage tone="danger">{describeError(create.error)}</InlineMessage> : null}
      <FormButtons busy={create.isPending} onCancel={() => leave()} />
    </form>
  );
}

/** W: 이름 · 맥이 보고한 저장소 · 외부 소스(선택) · 서버 사본 이어받기. */
function NewPlanWorkspace() {
  const state = useCollection();
  if (state.isLoading) { return <ListSkeleton rows={4} />; }
  if (state.error || !state.data) { return <ErrorState onRetry={() => void state.refetch()} description={describeError(state.error)} />; }
  return <PlanForm state={state.data} />;
}

function folderErrors(name: string, folders: string[]): Record<string, string> {
  const errors: Record<string, string> = {};
  if (!name.trim()) { errors.name = t("settings.name_required"); }
  if (folders.some((f) => !f.startsWith("/"))) { errors.folders = t("settings.collect.err.abs_paths"); }
  return errors;
}

/** S: 이름 · 저장소 폴더(한 줄에 하나). 외부 소스는 만든 뒤 작업 공간 화면의 `외부 소스 추가` 에서. */
function NewLocalWorkspace() {
  const t = useT();
  const [name, setName] = useState("");
  const [text, setText] = useState("");
  const [errors, setErrors] = useState<Record<string, string>>({});
  const create = useCreateWorkspaceWithFolders();
  const leave = useLeave();
  function submit(event: FormEvent) {
    event.preventDefault();
    const folders = text.split("\n").map((f) => f.trim()).filter(Boolean);
    const found = folderErrors(name, folders);
    setErrors(found);
    if (Object.keys(found).length > 0) { return; }
    create.mutate({ name: name.trim(), folders }, {
      onSuccess: (ws) => { chooseWorkspace(ws.id); notify(t("settings.collect.created")); leave(`/settings/collect/${encodeURIComponent(ws.id)}`); },
    });
  }
  return (
    <form onSubmit={submit} noValidate aria-label={t("settings.new_workspace")} className="flex flex-col gap-8">
      <TextField label={t("settings.name")} placeholder={t("settings.collect.name_placeholder")} value={name} onValueChange={({ value }) => setName(value)} errorMessage={errors.name} invalid={!!errors.name} />
      <Section title={t("settings.repos")}>
        <TextField multiline label={t("settings.collect.folder")} placeholder="/Users/me/repo/app" value={text} onValueChange={({ value }) => setText(value)}
          description={t("settings.collect.folders_hint")} errorMessage={errors.folders} invalid={!!errors.folders} textareaProps={{ rows: 4, spellCheck: false }} />
      </Section>
      {create.error ? <InlineMessage tone="danger">{describeError(create.error)}</InlineMessage> : null}
      <FormButtons busy={create.isPending} onCancel={() => leave()} />
    </form>
  );
}

/** 설정 › 수집 › 새 작업 공간 `?new=1`(시안 scrNewWs) — 옛 만들기 4가지 방식을 한 폼으로. */
export function NewWorkspace({ plan }: { plan: boolean }) {
  const t = useT();
  usePageActions(null);
  useScreenTitle(t("settings.new_workspace"));
  return __WITEMS__ && plan ? <NewPlanWorkspace /> : <NewLocalWorkspace />;
}
