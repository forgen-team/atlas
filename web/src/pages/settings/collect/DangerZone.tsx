import { useNavigate } from "react-router-dom";
import { Button, InlineMessage, useConfirm } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import type { Workspace } from "@/src/shared/api/types";
import { notify } from "@/src/shared/lib/notice";
import { useDeleteWorkspace } from "../api";

/** 작업 공간 위험 구역(S, 재설계 §2-6): `'이름' 삭제` — 이름을 입력해야 지우는 확인 창. */
export function DangerZone({ workspace }: { workspace: Workspace }) {
  const t = useT();
  const del = useDeleteWorkspace();
  const navigate = useNavigate();
  const confirm = useConfirm();
  async function ask() {
    del.reset();
    const ok = await confirm({
      title: t("settings.collect.delete", { name: workspace.name }),
      description: t("settings.collect.delete_desc", { file: workspace.dbFile }),
      confirmLabel: t("settings.collect.delete_confirm"),
      tone: "danger",
      typeToConfirm: workspace.name,
    });
    if (!ok) { return; }
    del.mutate(workspace.id, {
      onSuccess: () => {
        notify(t("settings.collect.deleted", { name: workspace.name }));
        navigate("/settings/collect", { replace: true });
      },
    });
  }
  return (
    <section aria-labelledby="danger-heading" className="flex flex-col gap-3 border-t border-line pt-6">
      <h2 id="danger-heading" className="text-base text-danger">{t("settings.danger_zone")}</h2>
      <div><Button variant="danger" disabled={del.isPending} onClick={() => void ask()}>{t("settings.collect.delete", { name: workspace.name })}</Button></div>
      {del.error ? <InlineMessage tone="danger">{describeError(del.error)}</InlineMessage> : null}
    </section>
  );
}
