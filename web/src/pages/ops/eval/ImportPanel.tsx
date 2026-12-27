import { useId, useState, type ChangeEvent } from "react";
import { Button, InlineMessage, TextField } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { describeError } from "@/src/shared/api/client";
import { notify } from "@/src/shared/lib/notice";
import { ImportRejected, useImportItems } from "./api";

const SAMPLE_HEAD = "type,question,expected,refs,answerable,change,breaks,note\npolicy,";
const SAMPLE_TAIL = ",calcDiscount,src/pay/service.ts,true,,,";

/** 파일(JSON·CSV)을 고르거나 붙여 넣어 문항을 넣는다 — 하나라도 틀리면 아무것도 넣지 않고 줄마다 이유를 보인다. */
export function ImportPanel({ ws, onDone }: { ws: string; onDone: () => void }) {
  const t = useT();
  const [text, setText] = useState("");
  const run = useImportItems(ws);
  const fileId = useId();
  async function pick(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    if (file) { setText(await file.text()); }
  }
  function submit() {
    run.mutate(text, {
      onSuccess: (r) => {
        notify(r.skipped ? t("ops.import.done_skipped", { count: r.created, skipped: r.skipped }) : t("ops.import.done", { count: r.created }));
        onDone();
      },
    });
  }
  const rejected = run.error instanceof ImportRejected ? run.error : null;
  return (
    <div role="group" aria-label={t("ops.import.label")} className="flex flex-col gap-3 rounded-xl border border-line p-4">
      <div className="flex flex-col gap-1">
        <label htmlFor={fileId} className="text-sm font-medium text-fg">{t("ops.import.file")}</label>
        <input id={fileId} type="file" accept=".json,.csv,application/json,text/csv" onChange={(e) => void pick(e)} className="text-sm text-fg-secondary" />
      </div>
      <TextField multiline label={t("ops.import.paste")} value={text} placeholder={`${SAMPLE_HEAD}${t("ops.import.sample_question")}${SAMPLE_TAIL}`} onValueChange={({ value }) => setText(value)} textareaProps={{ rows: 6 }}
        description={t("ops.import.paste_hint")} />
      {rejected ? (
        <div role="alert" className="flex flex-col gap-1 rounded-md bg-danger-subtle px-3 py-2 text-sm text-danger">
          <p>{rejected.message}</p>
          <ul className="list-disc pl-5">{rejected.lines.map((l) => <li key={l.line}>{t("ops.import.line_error", { line: l.line, error: l.error })}</li>)}</ul>
        </div>
      ) : run.error ? <InlineMessage tone="danger">{describeError(run.error)}</InlineMessage> : null}
      <div className="flex gap-2">
        <Button variant="primary" disabled={!text.trim() || run.isPending} onClick={submit}>{t("ops.import")}</Button>
        <Button onClick={onDone}>{t("ops.close")}</Button>
      </div>
    </div>
  );
}
