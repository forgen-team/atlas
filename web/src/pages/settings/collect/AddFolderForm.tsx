import { useState, type FormEvent } from "react";
import { Button, InlineMessage, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useAddGitSource } from "@/src/shared/api/atlas";
import { useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { SHEET_BODY } from "@/src/pages/today/SetupDialogs";

/** 저장소 폴더 추가 시트 본문(S): 절대 경로. 서버가 저장소 최상위를 찾아 등록하고, 이미 있으면 그대로 돌려준다. */
export function AddFolderForm({ workspaceId, onDone }: { workspaceId: string; onDone: () => void }) {
  const t = useT();
  const [path, setPath] = useState("");
  const [error, setError] = useState<string | undefined>();
  const add = useAddGitSource(workspaceId);
  function submit(event: FormEvent) {
    event.preventDefault();
    const value = path.trim();
    if (!value.startsWith("/")) { setError(t("settings.collect.err.abs_path")); return; }
    setError(undefined);
    add.mutate(value, { onSuccess: (source) => { notify(t("settings.collect.folder_added", { name: source.name })); onDone(); } });
  }
  return (
    <form onSubmit={submit} noValidate aria-label={t("settings.collect.add_folder_title")} className={SHEET_BODY}>
      <TextField label={t("settings.collect.folder")} placeholder="/Users/me/repo/app" value={path} onValueChange={({ value }) => setPath(value)}
        description={t("settings.collect.folder_hint")} errorMessage={error} invalid={!!error}
        inputProps={{ autoComplete: "off", spellCheck: false, autoFocus: true }} />
      {add.error ? <InlineMessage tone="danger">{describeError(add.error)}</InlineMessage> : null}
      <div className="mt-2 flex justify-end gap-2">
        <Button onClick={onDone}>{t("settings.cancel")}</Button>
        <Button type="submit" variant="primary" disabled={add.isPending}>{add.isPending ? t("settings.adding") : t("settings.collect.add_folder")}</Button>
      </div>
    </form>
  );
}
