import { useState, type FormEvent } from "react";
import { Button, ErrorState, InlineMessage, ListSkeleton, Section, Select, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { READ_ONLY_REASON } from "@/src/shared/lib/read-only";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { useNoise, useSaveNoise, type NoiseRepo, type NoiseView, type RepoRole } from "./noise-api";

const FILE_LABELS: Record<string, MessageKey> = {
  code: "settings.noise.file.code", test: "settings.noise.file.test", generated: "settings.noise.file.generated", config: "settings.noise.file.config", doc: "settings.noise.file.doc",
};
const REPO_LABELS: Record<RepoRole, MessageKey> = { code: "settings.noise.role.code", doc: "settings.noise.role.doc", config: "settings.noise.role.config" };
type T = ReturnType<typeof useT>;
/** Select 는 빈 값을 옵션으로 못 쓰므로 '자동'을 이 값으로 둔다(저장할 때는 빼고 보낸다). */
const AUTO = "auto";

function filesLine(t: T, files: NoiseRepo["files"]): string {
  const f = files ?? {};
  return Object.keys(FILE_LABELS).filter((k) => f[k]).map((k) => `${t(FILE_LABELS[k]!)} ${f[k]}`).join(" · ");
}

function RepoRoles({ repos, roles, setRoles, readOnly }: {
  repos: NoiseRepo[]; roles: Record<string, RepoRole | "">; setRoles: (r: Record<string, RepoRole | "">) => void; readOnly: boolean;
}) {
  const t = useT();
  if (repos.length === 0) { return null; }
  return (
    <Section title={t("settings.noise.roles")}>
      <ul className="flex flex-col gap-2">
        {repos.map((r) => (
          <li key={r.sourceId} className="flex flex-col gap-1 fold:flex-row fold:items-center fold:justify-between">
            <span className="min-w-0 text-sm text-fg">{r.source} <span className="text-xs text-fg-muted">{filesLine(t, r.files)}</span></span>
            <Select label={<span className="sr-only">{t("settings.noise.role_of", { name: r.source })}</span>} value={roles[r.sourceId] || AUTO} disabled={readOnly}
              onValueChange={(v) => setRoles({ ...roles, [r.sourceId]: v === AUTO ? "" : (v as RepoRole) })}
              options={[{ value: AUTO, label: t("settings.noise.auto", { role: t(REPO_LABELS[r.auto]) }) }, ...(Object.keys(REPO_LABELS) as RepoRole[]).map((k) => ({ value: k, label: t(REPO_LABELS[k]) }))]} />
          </li>
        ))}
      </ul>
    </Section>
  );
}

function NoiseForm({ ws, view, readOnly }: { ws: string; view: NoiseView; readOnly: boolean }) {
  const t = useT();
  const [paths, setPaths] = useState(view.settings.excludePaths.join("\n"));
  const [roles, setRoles] = useState<Record<string, RepoRole | "">>(view.settings.repoRoles);
  const save = useSaveNoise(ws);
  function submit(event: FormEvent) {
    event.preventDefault();
    const repoRoles = Object.fromEntries(Object.entries(roles).filter(([, r]) => r)) as Record<string, RepoRole>;
    save.mutate({ excludePaths: paths.split("\n").map((p) => p.trim()).filter(Boolean), repoRoles }, { onSuccess: () => notify(t("settings.saved")) });
  }
  return (
    <form onSubmit={submit} aria-label={t("settings.noise.form")} className="flex flex-col gap-6">
      <Section title={t("settings.noise.paths")}>
        <div className="flex flex-col gap-3">
          {readOnly ? <ReadOnlyNote>{READ_ONLY_REASON.settings}</ReadOnlyNote> : null}
          <TextField multiline value={paths} readOnly={readOnly} onValueChange={({ value }) => setPaths(value)}
            textareaProps={{ rows: 4, "aria-label": t("settings.noise.paths") }} placeholder={"legacy\nsrc/old/\n*.snap"}
            description={t("settings.noise.paths_hint")} />
        </div>
      </Section>
      <RepoRoles repos={view.repos ?? []} roles={roles} setRoles={setRoles} readOnly={readOnly} />
      {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
      {readOnly ? null : <div><Button type="submit" variant="primary" disabled={save.isPending}>{t("settings.save")}</Button></div>}
    </form>
  );
}

/** 노이즈 빼기의 작업 공간 규칙(더 뺄 경로·저장소 역할) — 단독판은 편집, 읽기 전용 사본은 값만. */
export function NoiseSection({ ws, readOnly }: { ws: string; readOnly: boolean }) {
  const noise = useNoise(ws);
  if (noise.isLoading) { return <ListSkeleton rows={3} />; }
  if (noise.error || !noise.data) { return <ErrorState onRetry={() => void noise.refetch()} description={describeError(noise.error)} />; }
  return <NoiseForm key={`${ws}-${noise.dataUpdatedAt}`} ws={ws} view={noise.data} readOnly={readOnly} />;
}
