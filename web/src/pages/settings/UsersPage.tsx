import { useState, type FormEvent } from "react";
import { Check } from "lucide-react";
import { Badge, Button, Chip, ErrorState, InlineMessage, ListSkeleton, Switch, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { READ_ONLY_REASON, useReadOnly } from "@/src/shared/lib/read-only";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { useSaveUsers, useStructure, type Box, type UserType } from "@/src/pages/features/map/structureApi";
import { editsOf, isApp } from "@/src/pages/features/map/structureModel";

/**
 * 사용자 유형 `/settings/users`(2026-12-18 오너: 구조 지도의 사용자 유형은 자동 추정이 기본, 설정에서 이름·연결 앱을 고치거나 끈다 — 설정 값이 이긴다).
 * 추정한 유형마다 이름·쓰는 앱·지도에 보이기, 추정으로 되돌리기. 직접 더한 유형은 빼기. 저장은 한 번에.
 */
export function UsersPage() {
  usePageActions(null);
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const structure = useStructure(ws);
  const readOnly = useReadOnly();
  if (isLoading || structure.isLoading) { return <ListSkeleton rows={4} />; }
  const failed = error ?? structure.error;
  if (failed) { return <ErrorState onRetry={() => { void refetch(); void structure.refetch(); }} description={describeError(failed)} />; }
  if (!ws || !structure.data) { return <SetupEmpty to="/settings/collect" />; }
  const apps = structure.data.nodes.filter((n) => isApp(n.kind)).sort((a, b) => Number(b.kind === "fe") - Number(a.kind === "fe") || a.name.localeCompare(b.name));
  return <UsersForm key={structure.dataUpdatedAt} ws={ws} initial={structure.data.users} apps={apps} readOnly={readOnly} />;
}

function UsersForm({ ws, initial, apps, readOnly }: { ws: string; initial: UserType[]; apps: Box[]; readOnly: boolean }) {
  const t = useT();
  const [rows, setRows] = useState(initial);
  const [missing, setMissing] = useState(false);
  const save = useSaveUsers(ws);
  const set = (id: string, patch: Partial<UserType>) => setRows((list) => list.map((u) => (u.id === id ? { ...u, ...patch } : u)));
  const [fresh, setFresh] = useState<string | null>(null);
  const add = () => {
    const id = `user:c:${Date.now().toString(36)}`;
    setFresh(id);
    setRows((list) => [...list, { id, name: t("settings.users.new_name"), apps: [], off: false, auto: false, edited: false, evidence: [] }]);
  };
  const submit = (e: FormEvent) => {
    e.preventDefault();
    if (readOnly) { return; }
    if (rows.some((u) => !u.auto && !u.name.trim())) {
      setMissing(true);
      const form = e.currentTarget;
      requestAnimationFrame(() => form.querySelector<HTMLInputElement>("input[aria-invalid='true']")?.focus());
      return;
    }
    setMissing(false);
    save.mutate(editsOf(rows), { onSuccess: () => notify(t("settings.users.saved")) });
  };
  return (
    <form onSubmit={submit} aria-label={t("settings.users.list")} className="flex w-full min-w-0 flex-col gap-6">
      {readOnly ? <ReadOnlyNote>{READ_ONLY_REASON.settings}</ReadOnlyNote> : null}
      {apps.length === 0 ? <p className="text-sm text-fg-muted">{t("settings.users.empty")}</p> : null}
      <ul className="flex flex-col gap-4">
        {rows.map((u) => {
          const guess = initial.find((g) => g.id === u.id);
          const changed = u.auto && (u.name !== u.guessName || u.off || !sameApps(u.apps, u.guessApps ?? []));
          return (
            <li key={u.id} className="flex flex-col gap-3 border border-line bg-canvas-elevated p-4">
              <div className="flex flex-wrap items-center justify-between gap-2">
                <div className="flex items-center gap-2">
                  <Badge tone={u.auto ? "neutral" : "informative"}>{t(u.auto ? "settings.users.auto" : "settings.users.added")}</Badge>
                  {changed ? <Badge tone="warning">{t("settings.users.edited")}</Badge> : null}
                </div>
                <div className="flex items-center gap-4">
                  {readOnly ? null : u.auto ? (
                    <Button variant="ghost" size="sm" disabled={!changed || !guess}
                      onClick={() => set(u.id, { name: u.guessName ?? u.name, apps: u.guessApps ?? [], off: false })}>{t("settings.users.reset")}</Button>
                  ) : (
                    <Button variant="ghost" size="sm" onClick={() => setRows((list) => list.filter((x) => x.id !== u.id))}>{t("settings.users.remove")}</Button>
                  )}
                  <Switch label={t("settings.users.shown")} checked={!u.off} disabled={readOnly} onCheckedChange={(on) => set(u.id, { off: !on })} />
                </div>
              </div>
              <TextField label={t("settings.users.name")} value={u.name} readOnly={readOnly} onValueChange={({ value }) => set(u.id, { name: value })}
                errorMessage={missing && !u.auto && !u.name.trim() ? t("settings.users.name_needed") : undefined} invalid={missing && !u.auto && !u.name.trim()} inputProps={{ maxLength: 40, autoFocus: u.id === fresh }} />
              <fieldset className="flex flex-col gap-2">
                <legend className="mb-1 text-sm font-medium text-fg">{t("settings.users.apps")}</legend>
                <div className="flex flex-wrap gap-2">
                  {apps.map((a) => {
                    const on = u.apps.includes(a.sourceId);
                    return (
                      <Chip key={a.sourceId} selected={on} disabled={readOnly} icon={<Check aria-hidden="true" className={on ? "size-3.5" : "size-3.5 opacity-0"} />}
                        onSelectedChange={(next) => set(u.id, { apps: next ? [...u.apps, a.sourceId] : u.apps.filter((x) => x !== a.sourceId) })}>{a.name}</Chip>
                    );
                  })}
                </div>
              </fieldset>
              {u.evidence.length > 0 ? <p className="text-xs text-fg-muted">{t("settings.users.evidence", { list: u.evidence.join(" · ") })}</p> : null}
            </li>
          );
        })}
      </ul>
      {readOnly ? null : (
        <div className="sticky bottom-0 z-20 flex flex-col gap-2 border-t border-line bg-canvas py-3">
          {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
          <div className="flex flex-wrap gap-2">
            <Button type="submit" variant="primary" loading={save.isPending}>{t("settings.users.save")}</Button>
            <Button variant="secondary" onClick={add}>{t("settings.users.add")}</Button>
          </div>
        </div>
      )}
    </form>
  );
}

function sameApps(a: string[], b: string[]): boolean {
  return a.length === b.length && a.every((x) => b.includes(x));
}
