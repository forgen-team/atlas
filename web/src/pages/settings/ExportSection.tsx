import { useState, type FormEvent } from "react";
import { Download, Send } from "lucide-react";
import { Button, Checkbox, ErrorState, InlineMessage, ListSkeleton, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { useIsWitemsMode } from "@/src/shared/api/app-mode";
import { READ_ONLY_REASON } from "@/src/shared/lib/read-only";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { downloadUrl, useExportSettings, useSaveExportSettings, useSendToPunisher, type ExportSettings } from "./api";

function Downloads({ ws }: { ws: string }) {
  const t = useT();
  return (
    <div className="flex flex-wrap gap-2">
      <Button asChild variant="secondary"><a href={downloadUrl(ws, "/export/cards?format=json")} download><Download className="h-4 w-4" aria-hidden="true" />{t("settings.export_json")}</a></Button>
      <Button asChild variant="secondary"><a href={downloadUrl(ws, "/export/cards?format=csv")} download><Download className="h-4 w-4" aria-hidden="true" />{t("settings.export_csv")}</a></Button>
    </div>
  );
}

function WriteButtons({ ws, canSend, saving }: { ws: string; canSend: boolean; saving: boolean }) {
  const t = useT();
  const send = useSendToPunisher(ws);
  const sendAll = () => send.mutate(undefined, {
    onSuccess: (r) => notify(t("settings.export.sent", { sent: r.sent, unchanged: r.unchanged, failed: r.failed?.length ?? 0 }), (r.failed?.length ?? 0) > 0 ? "error" : "info"),
  });
  return (
    <>
      {send.error ? <InlineMessage tone="danger">{describeError(send.error)}</InlineMessage> : null}
      <div className="flex flex-wrap gap-2">
        <Button type="submit" variant="primary" disabled={saving}>{t("settings.save")}</Button>
        <Button onClick={sendAll} disabled={send.isPending || !canSend}><Send className="h-4 w-4" aria-hidden="true" />{t("settings.export.send_now")}</Button>
      </div>
    </>
  );
}

function ExportForm({ ws, initial, readOnly }: { ws: string; initial: ExportSettings; readOnly: boolean }) {
  const t = useT();
  const [form, setForm] = useState(initial);
  const save = useSaveExportSettings(ws);
  // Witems 셸 안에서는 이 맥의 로컬 주소(127.0.0.1)가 뜻이 없다 — 예시 글자도 보이지 않게 한다(QA-20).
  const local = !useIsWitemsMode();
  function submit(event: FormEvent) {
    event.preventDefault();
    if (readOnly) { return; }
    save.mutate(form, { onSuccess: () => notify(t("settings.saved")) });
  }
  return (
    <form onSubmit={submit} aria-label={t("settings.export.form")} className="flex flex-col gap-4">
      {readOnly ? <ReadOnlyNote>{READ_ONLY_REASON.settings}</ReadOnlyNote> : null}
      <TextField label={t("settings.export.punisher_url")} placeholder={local ? "http://127.0.0.1:4710" : undefined} value={form.punisherUrl} readOnly={readOnly}
        onValueChange={({ value }) => setForm({ ...form, punisherUrl: value })} inputProps={{ type: "url" }} />
      <TextField label={t("settings.export.atlas_url")} placeholder={local ? "http://127.0.0.1:4720" : undefined} value={form.atlasUrl} readOnly={readOnly}
        onValueChange={({ value }) => setForm({ ...form, atlasUrl: value })} inputProps={{ type: "url" }} />
      <Checkbox label={t("settings.export.include_decision")} checked={form.includeDecision} disabled={readOnly}
        onCheckedChange={(includeDecision) => setForm({ ...form, includeDecision })} />
      {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
      {readOnly ? null : <WriteButtons ws={ws} canSend={Boolean(initial.punisherUrl)} saving={save.isPending} />}
      <Downloads ws={ws} />
    </form>
  );
}

/** 복습으로 보내기(punisher 연결): 주소·결정 이유 포함·atlas 주소, 지금 보내기와 파일 내보내기. W 는 값만. */
export function ExportSection({ ws, readOnly }: { ws: string; readOnly: boolean }) {
  const settings = useExportSettings(ws);
  if (settings.isLoading) { return <ListSkeleton rows={2} />; }
  if (settings.error || !settings.data) { return <ErrorState onRetry={() => void settings.refetch()} description={describeError(settings.error)} />; }
  return <ExportForm key={`${ws}-${settings.dataUpdatedAt}`} ws={ws} initial={settings.data} readOnly={readOnly} />;
}
