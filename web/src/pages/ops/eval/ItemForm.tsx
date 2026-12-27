import { useState, type FormEvent } from "react";
import { Button, Checkbox, InlineMessage, Select, TextField } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { describeError } from "@/src/shared/api/client";
import { notify } from "@/src/shared/lib/notice";
import { useSaveItem, type EvalItem, type EvalItemInput, type ItemType } from "./api";
import { fromLines, toLines, TYPE_LABELS, TYPE_ORDER } from "./labels";

function Area({ label, value, onChange, hint, rows = 3, required }: { label: string; value: string; onChange: (v: string) => void; hint?: string; rows?: number; required?: boolean }) {
  return <TextField multiline label={label} value={value} required={required} onValueChange={({ value: v }) => onChange(v)} description={hint} textareaProps={{ rows }} />;
}

interface Draft {
  type: ItemType;
  question: string;
  expected: string;
  refs: string;
  answerable: boolean;
  change: string;
  breaks: string;
  note: string;
}

const toDraft = (it?: EvalItem): Draft => ({
  type: it?.type ?? "flow", question: it?.question ?? "", expected: it?.expected ?? "", refs: toLines(it?.refs),
  answerable: it?.answerable ?? true, change: toLines(it?.change), breaks: toLines(it?.breaks), note: it?.note ?? "",
});

const toInput = (d: Draft): EvalItemInput => ({
  type: d.type, question: d.question, expected: d.expected, refs: fromLines(d.refs), answerable: d.type === "trap" ? false : d.answerable,
  change: d.type === "impact" ? fromLines(d.change) : [], breaks: d.type === "impact" ? fromLines(d.breaks) : [], note: d.note,
});

/** 문항 추가·편집(질문·정답 요지·정답 근거 위치·답할 수 있음, 영향 문항은 바꿀 곳·깨지는 곳). */
export function ItemForm({ ws, item, onDone }: { ws: string; item?: EvalItem; onDone: () => void }) {
  const t = useT();
  const [d, setD] = useState<Draft>(() => toDraft(item));
  const save = useSaveItem(ws);
  function submit(event: FormEvent) {
    event.preventDefault();
    save.mutate({ id: item?.id, input: toInput(d) }, {
      onSuccess: () => {
        notify(item ? t("ops.item.updated") : t("ops.item.added"));
        onDone();
      },
    });
  }
  const trap = d.type === "trap";
  return (
    <form onSubmit={submit} aria-label={item ? t("ops.item.edit") : t("ops.item.add")} className="flex flex-col gap-3 rounded-xl border border-line p-4">
      <Select label={t("ops.item.type")} value={d.type} onValueChange={(v) => setD({ ...d, type: v as ItemType })}
        options={TYPE_ORDER.map((type) => ({ value: type, label: TYPE_LABELS[type] }))} />
      <Area label={t("ops.item.question")} value={d.question} onChange={(question) => setD({ ...d, question })} rows={2} required />
      <Area label={t("ops.item.expected")} value={d.expected} onChange={(expected) => setD({ ...d, expected })} hint={trap ? t("ops.item.expected_trap_hint") : undefined} />
      <Area label={t("ops.item.refs")} value={d.refs} onChange={(refs) => setD({ ...d, refs })} hint={t("ops.item.refs_hint")} />
      <Checkbox label={trap ? t("ops.item.answerable_trap") : t("ops.item.answerable")} checked={trap ? false : d.answerable} disabled={trap}
        onCheckedChange={(answerable) => setD({ ...d, answerable })} />
      {d.type === "impact" ? (
        <>
          <Area label={t("ops.item.change")} value={d.change} onChange={(change) => setD({ ...d, change })} rows={2} hint={t("ops.item.change_hint")} />
          <Area label={t("ops.item.breaks")} value={d.breaks} onChange={(breaks) => setD({ ...d, breaks })} hint={t("ops.item.breaks_hint")} />
        </>
      ) : null}
      <Area label={t("ops.note")} value={d.note} onChange={(note) => setD({ ...d, note })} rows={2} />
      {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={save.isPending || !d.question.trim()}>{item ? t("ops.save") : t("ops.add")}</Button>
        <Button onClick={onDone}>{t("ops.cancel")}</Button>
      </div>
    </form>
  );
}
