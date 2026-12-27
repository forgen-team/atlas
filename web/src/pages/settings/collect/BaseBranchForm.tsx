import { useState, type FormEvent } from "react";
import { Button, ErrorState, InlineMessage, ListSkeleton, Select } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useSetSourceBase, useSourceBranches } from "@/src/shared/api/atlas";
import type { Source } from "@/src/shared/api/types";
import { useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { SHEET_BODY } from "@/src/pages/today/SetupDialogs";
import { baseBranchOptions } from "./collect-plan-form";

/** 저장소 기준 브랜치 시트 본문(맥 화면): 그 폴더의 브랜치 중 하나 또는 지정 안 함. 이 브랜치에 새 커밋이 들어오면 변경 기록에 남는다. */
export function BaseBranchForm({ workspaceId, source, onDone }: { workspaceId: string; source: Source; onDone: () => void }) {
  const t = useT();
  const branches = useSourceBranches(workspaceId, source.id);
  const save = useSetSourceBase(workspaceId);
  const [base, setBase] = useState(source.base ?? "");
  if (branches.isLoading) { return <div className={SHEET_BODY}><ListSkeleton rows={2} /></div>; }
  if (branches.error) { return <div className={SHEET_BODY}><ErrorState onRetry={() => void branches.refetch()} description={describeError(branches.error)} /></div>; }
  const names = baseBranchOptions({ branches: branches.data?.branches, defaultBranch: branches.data?.default }, base);
  function submit(event: FormEvent) {
    event.preventDefault();
    save.mutate({ id: source.id, base }, { onSuccess: () => { notify(t("settings.collect.base_branch_saved", { name: source.name })); onDone(); } });
  }
  return (
    <form onSubmit={submit} aria-label={t("settings.collect.base_branch_of", { name: source.name })} className={SHEET_BODY}>
      <Select label={t("settings.collect.base_branch")} value={base} onValueChange={setBase}
        description={t("settings.collect.base_branch_hint")}
        options={[{ value: "", label: t("settings.collect.base_branch_current") }, ...names.map((b) => ({ value: b, label: b }))]} />
      {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
      <div className="mt-2 flex justify-end gap-2">
        <Button onClick={onDone}>{t("settings.cancel")}</Button>
        <Button type="submit" variant="primary" disabled={save.isPending}>{save.isPending ? t("settings.saving") : t("settings.save")}</Button>
      </div>
    </form>
  );
}
