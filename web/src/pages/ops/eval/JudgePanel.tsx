import { useEffect, useRef, useState, type KeyboardEvent } from "react";
import { Button, Chip, InlineMessage, TextField } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { describeError } from "@/src/shared/api/client";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { notify } from "@/src/shared/lib/notice";
import { useSaveJudgment, type EvalResult, type Judgment } from "./api";
import { JudgeAnswer } from "./JudgeAnswer";
import { CORRECTNESS, TYPE_LABELS } from "./labels";

const initial = (r: EvalResult): Judgment => r.judgment
  ? { ...r.judgment, claims: r.judgment.claims ?? [], evidence: r.judgment.evidence ?? [], saidUnknown: r.judgment.saidUnknown ?? null }
  : { correctness: "", usefulness: 0, saidUnknown: r.facts.autoUnknown, claims: [], evidence: [], note: "" };

function Controls({ j, answerable, onChange }: { j: Judgment; answerable: boolean; onChange: (j: Judgment) => void }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-3">
      <div role="group" aria-label={t("ops.judge.correctness")} className="flex flex-wrap items-center gap-2">
        <span className="w-16 text-sm text-fg">{t("ops.judge.correctness")}</span>
        {CORRECTNESS.map((c) => (
          <span key={c.value} aria-keyshortcuts={c.key}>
            <Chip selected={j.correctness === c.value} onSelectedChange={(on) => onChange({ ...j, correctness: on ? c.value : "" })}>
              {c.label} <kbd className="text-xs text-fg-muted">{c.key.toUpperCase()}</kbd>
            </Chip>
          </span>
        ))}
        {!answerable ? <span className="text-xs text-fg-muted">{t("ops.judge.trap_note")}</span> : null}
      </div>
      <div role="group" aria-label={t("ops.judge.unknown_label")} className="flex flex-wrap items-center gap-2">
        <span className="w-16 text-sm text-fg">{t("ops.judge.unknown")}</span>
        <span aria-keyshortcuts="u">
          <Chip selected={j.saidUnknown === true} onSelectedChange={(on) => onChange({ ...j, saidUnknown: on })}>
            {t("ops.judge.said_unknown")} <kbd className="text-xs text-fg-muted">U</kbd>
          </Chip>
        </span>
      </div>
      <div role="group" aria-label={t("ops.judge.usefulness")} className="flex flex-wrap items-center gap-2">
        <span className="w-16 text-sm text-fg">{t("ops.judge.usefulness")}</span>
        {[1, 2, 3, 4, 5].map((n) => (
          <span key={n} aria-keyshortcuts={String(n)}>
            <Chip selected={j.usefulness === n} onSelectedChange={(on) => onChange({ ...j, usefulness: on ? n : 0 })}>{n}</Chip>
          </span>
        ))}
      </div>
      <TextField multiline label={t("ops.note")} value={j.note} onValueChange={({ value }) => onChange({ ...j, note: value })} textareaProps={{ rows: 2 }} />
    </div>
  );
}

function Expected({ r }: { r: EvalResult }) {
  const t = useT();
  const f = r.facts;
  return (
    <div className="flex flex-col gap-1 rounded-md bg-canvas-hover p-3 text-sm">
      <span className="text-xs text-fg-secondary">{r.item.answerable ? t("ops.item.expected") : t("ops.judge.expected_trap")}</span>
      <span className="text-fg">{r.item.expected || "—"}</span>
      {r.item.refs.length ? <span className="break-all text-xs text-fg-secondary">{t("ops.judge.refs", { refs: r.item.refs.join(", ") })}</span> : null}
      {(f.breaks ?? []).length ? (
        <span className="text-xs text-fg-secondary">{t("ops.judge.breaks", { breaks: (f.breaks ?? []).map((b) => `${b.found ? "✓" : "✗"} ${b.expect}`).join(" · ") })}</span>
      ) : null}
      {f.impactError ? <span className="text-xs text-warning">{t("ops.judge.impact_error", { error: f.impactError })}</span> : null}
      <span className="text-xs text-fg-muted">{t("ops.judge.citations", { passed: f.citationsPassed, total: f.citations })}{f.repeated ? ` · ${sameSet(f.set, f.set2) ? t("ops.judge.repeat_same") : t("ops.judge.repeat_diff")}` : ""}</span>
    </div>
  );
}

function sameSet(a: string[] | null | undefined, b: string[] | null | undefined): boolean {
  const x = [...(a ?? [])].sort();
  const y = [...(b ?? [])].sort();
  return x.length === y.length && x.every((v, i) => v === y[i]);
}

interface ItemProps {
  ws: string;
  runId: string;
  r: EvalResult;
  index: number;
  count: number;
  move: (to: number) => void;
  /** 이동해서 다시 그린 것이면 키보드 판정이 이어지게 초점을 준다 */
  focus: boolean;
}

function JudgeItem({ ws, runId, r, index, count, move, focus }: ItemProps) {
  const t = useT();
  const [j, setJ] = useState<Judgment>(() => initial(r));
  const ref = useRef<HTMLElement>(null);
  useEffect(() => {
    if (focus) { ref.current?.focus(); }
  }, [focus]);
  const save = useSaveJudgment(ws, runId);
  const saveNext = () => save.mutate({ itemId: r.item.id, judgment: j }, {
    onSuccess: () => {
      notify(t("ops.judge.saved", { n: index + 1 }));
      move(index + 1);
    },
  });
  function onKey(e: KeyboardEvent<HTMLElement>) {
    if (e.target instanceof HTMLTextAreaElement || e.target instanceof HTMLInputElement || e.metaKey || e.ctrlKey || e.altKey) { return; }
    const key = e.key.toLowerCase();
    const c = CORRECTNESS.find((x) => x.key === key);
    if (c) { setJ({ ...j, correctness: j.correctness === c.value ? "" : c.value }); }
    else if (key >= "1" && key <= "5") { setJ({ ...j, usefulness: Number(key) }); }
    else if (key === "u") { setJ({ ...j, saidUnknown: !(j.saidUnknown === true) }); }
    else if (key === "s") { saveNext(); }
    else if (e.key === "ArrowRight") { move(index + 1); }
    else if (e.key === "ArrowLeft") { move(index - 1); }
    else { return; }
    e.preventDefault();
  }
  return (
    <section ref={ref} aria-labelledby="eval-judge-heading" tabIndex={0} onKeyDown={onKey} className={cn("flex flex-col gap-3 rounded-xl border border-line p-4", focusRing)}>
      <div className="flex flex-wrap items-center justify-between gap-2">
        <h2 id="eval-judge-heading" className="text-base">{t("ops.judge.heading", { n: index + 1, count })}</h2>
        <span className="text-xs text-fg-secondary">{TYPE_LABELS[r.item.type]} · {r.judgment ? t("ops.judge.judged") : t("ops.judge.pending")}</span>
      </div>
      <p className="text-sm font-medium text-fg">{r.item.question}</p>
      <Expected r={r} />
      <JudgeAnswer result={r} j={j} onChange={setJ} />
      <Controls j={j} answerable={r.item.answerable} onChange={setJ} />
      {save.error ? <InlineMessage tone="danger">{describeError(save.error)}</InlineMessage> : null}
      <div className="flex flex-wrap gap-2">
        <Button onClick={() => move(index - 1)} disabled={index === 0}>← {t("ops.prev")}</Button>
        <Button variant="primary" onClick={saveNext} disabled={save.isPending} aria-keyshortcuts="s">{t("ops.judge.save_next")} <kbd className="text-xs opacity-70">S</kbd></Button>
        <Button onClick={() => move(index + 1)} disabled={index >= count - 1}>{t("ops.next")} →</Button>
      </div>
      <p className="text-xs text-fg-muted">{t("ops.judge.keys")}</p>
    </section>
  );
}

/** 판정 화면 — 문항 하나씩(판정 대기인 첫 문항부터). 저장한 판정이 바뀌면 그 값으로 다시 그린다. */
export function JudgePanel({ ws, runId, results }: { ws: string; runId: string; results: EvalResult[] }) {
  const [index, setIndex] = useState(() => Math.max(0, results.findIndex((r) => !r.judgment)));
  const [moved, setMoved] = useState(false);
  if (results.length === 0) { return null; }
  const at = Math.min(index, results.length - 1);
  const r = results[at];
  const move = (to: number) => {
    setIndex(Math.max(0, Math.min(results.length - 1, to)));
    setMoved(true);
  };
  return <JudgeItem key={`${r.item.id}:${r.judgment?.judgedAt ?? ""}`} ws={ws} runId={runId} r={r} index={at} count={results.length} move={move} focus={moved} />;
}
