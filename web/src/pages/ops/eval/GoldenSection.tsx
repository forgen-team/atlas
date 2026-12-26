import { useId, useRef, useState, type ChangeEvent, type KeyboardEvent } from "react";
import { Download } from "lucide-react";
import {
  Button, ErrorState, InlineMessage, ListSkeleton, ReviewCard, SegmentedControl, SegmentedControlItem, TextField,
  type ReviewStatus,
} from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { describeError } from "@/src/shared/api/client";
import { isWitems } from "@/src/shared/config/runtime";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { labelsOf } from "@/src/shared/lib/labels-of";
import { notify } from "@/src/shared/lib/notice";
import {
  goldenExportUrl, useGoldenQueue, useImportJudgments, useJudge, useUndoJudgment,
  type GoldenImportResult, type GoldenItem, type GoldenKind, type GoldenQueue, type GoldenVerdict,
} from "./golden-api";

type Filter = GoldenKind | "all";

const KIND_LABELS: Record<GoldenKind, string> = labelsOf({ policy: "ops.golden.kind.policy", impact: "ops.golden.kind.impact", answer: "ops.golden.kind.answer" });

/** 판정 키(정책 23 §4 낱말: 승인 · 버림, 그리고 모르겠음). */
const KEYS: Record<string, GoldenVerdict> = { a: "confirmed", x: "rejected", s: "unsure" };

const status = (it: GoldenItem): ReviewStatus =>
  it.judgment?.verdict === "confirmed" ? "approved" : it.judgment?.verdict === "rejected" ? "discarded" : "pending";

/** 종류별 진행 + 맨 앞 "전체". 아래 카드의 `n / 전체 · 판정` 은 [전체] 일 때 이 합계와 같은 것을 센다(QA-43). */
function Progress({ q }: { q: GoldenQueue }) {
  const t = useT();
  const sampled = q.progress.reduce((n, p) => n + p.sampled, 0);
  const judged = q.progress.reduce((n, p) => n + p.judged, 0);
  return (
    <ul aria-label={t("ops.golden.progress")} className="flex flex-wrap gap-x-4 gap-y-1 text-sm text-fg-secondary">
      <li>{t("ops.golden.total")} <span className="tabular-nums text-fg">{judged}/{sampled}</span></li>
      {q.progress.map((p) => (
        <li key={p.kind}>
          {p.label} <span className="tabular-nums text-fg">{p.judged}/{p.sampled}</span>
          {p.empty ? <span className="text-xs text-fg-muted"> — {p.empty}</span> : null}
        </li>
      ))}
    </ul>
  );
}

function Evidence({ it }: { it: GoldenItem }) {
  return (
    <dl className="flex flex-col gap-1 text-sm">
      {it.lines.map((l, i) => (
        <div key={i} className="flex flex-col gap-1 fold:flex-row fold:gap-2">
          <dt className="shrink-0 text-xs text-fg-secondary fold:w-24">{l.label}</dt>
          <dd className="min-w-0 break-words text-fg">
            {l.text}{l.where ? <span className="ml-1 break-all text-xs text-fg-muted">{l.where}</span> : null}
          </dd>
        </div>
      ))}
    </dl>
  );
}

function ImportButton({ ws }: { ws: string }) {
  const t = useT();
  const run = useImportJudgments(ws);
  const [result, setResult] = useState<GoldenImportResult | null>(null);
  const [parseError, setParseError] = useState("");
  const fileId = useId();
  async function pick(event: ChangeEvent<HTMLInputElement>) {
    const file = event.target.files?.[0];
    event.target.value = "";
    if (!file) { return; }
    setResult(null);
    let body: unknown;
    try {
      body = JSON.parse(await file.text());
    } catch {
      setParseError(t("ops.golden.not_json"));
      return;
    }
    setParseError("");
    run.mutate(body, {
      onSuccess: (r) => {
        setResult(r);
        notify(t("ops.golden.imported", { added: r.added, skipped: r.skipped, failed: r.failed.length }));
      },
    });
  }
  return (
    <div className="flex flex-col gap-1">
      <label htmlFor={fileId} className="text-sm text-fg">{t("ops.golden.import")}</label>
      <input id={fileId} type="file" accept=".json,application/json" disabled={run.isPending} onChange={(e) => void pick(e)} className="text-sm text-fg-secondary" />
      {parseError ? <InlineMessage tone="danger">{parseError}</InlineMessage> : null}
      {run.error ? <InlineMessage tone="danger">{describeError(run.error)}</InlineMessage> : null}
      {result && result.failed.length > 0 ? (
        <ul role="alert" className="list-disc pl-4 text-sm text-danger">
          {result.failed.map((f) => <li key={f.index}>{t("ops.golden.line_error", { n: f.index + 1, reason: f.reason })}</li>)}
        </ul>
      ) : null}
    </div>
  );
}

function Queue({ ws, q }: { ws: string; q: GoldenQueue }) {
  const t = useT();
  const [filter, setFilter] = useState<Filter>("all");
  const items = filter === "all" ? q.items : q.items.filter((it) => it.kind === filter);
  const [index, setIndex] = useState(() => Math.max(0, q.items.findIndex((it) => !it.judgment)));
  const [note, setNote] = useState("");
  const [history, setHistory] = useState<GoldenItem[]>([]);
  const ref = useRef<HTMLElement>(null);
  const judge = useJudge(ws);
  const undo = useUndoJudgment(ws);
  const at = Math.min(index, Math.max(0, items.length - 1));
  const it = items[at];
  const judged = items.filter((x) => x.judgment).length;

  const move = (to: number) => {
    setIndex(Math.max(0, Math.min(items.length - 1, to)));
    setNote("");
    ref.current?.focus();
  };
  const nextOpen = (from: number) => {
    const rest = items.findIndex((x, i) => i > from && !x.judgment);
    return rest >= 0 ? rest : Math.min(items.length - 1, from + 1);
  };
  const decide = (verdict: GoldenVerdict) => {
    if (!it || judge.isPending) { return; }
    judge.mutate({ item: it, verdict, note }, {
      onSuccess: () => {
        setHistory((h) => [...h, it]);
        move(nextOpen(at));
      },
    });
  };
  const takeBack = (target: GoldenItem | undefined) => {
    if (!target || undo.isPending) { return; }
    undo.mutate(target, {
      onSuccess: () => {
        setHistory((h) => h.filter((x) => !(x.kind === target.kind && x.key === target.key)));
        const i = items.findIndex((x) => x.kind === target.kind && x.key === target.key);
        if (i >= 0) { move(i); }
        notify(t("ops.golden.undone"));
      },
    });
  };
  function onKey(e: KeyboardEvent<HTMLElement>) {
    if (e.target instanceof HTMLTextAreaElement || e.target instanceof HTMLInputElement || e.metaKey || e.ctrlKey || e.altKey) { return; }
    const key = e.key.toLowerCase();
    if (KEYS[key]) { decide(KEYS[key]); }
    else if (key === "z") { takeBack(it?.judgment ? it : history[history.length - 1]); }
    else if (e.key === "ArrowRight") { move(at + 1); }
    else if (e.key === "ArrowLeft") { move(at - 1); }
    else { return; }
    e.preventDefault();
  }

  return (
    <div className="flex flex-col gap-3">
      <Progress q={q} />
      <SegmentedControl aria-label={t("ops.golden.kind")} value={filter} className="self-start"
        onValueChange={(v) => { setFilter(v as Filter); setIndex(0); setNote(""); }}>
        <SegmentedControlItem value="all">{t("ops.all")}</SegmentedControlItem>
        {q.progress.map((p) => <SegmentedControlItem key={p.kind} value={p.kind}>{p.label}</SegmentedControlItem>)}
      </SegmentedControl>
      {!it ? <p className="text-sm text-fg-secondary">{t("ops.golden.empty")}</p> : (
        <section ref={ref} tabIndex={0} onKeyDown={onKey} aria-label={t("ops.judge.heading", { n: at + 1, count: items.length })}
          className={cn("flex flex-col gap-3 border border-line p-4", focusRing)}>
          <div className="flex flex-wrap items-center justify-between gap-2 text-xs text-fg-secondary">
            <span className="tabular-nums">{at + 1} / {items.length} · {t("ops.golden.judged", { count: judged })}</span>
            <span>{KIND_LABELS[it.kind]}{it.judgment?.verdict === "unsure" ? ` · ${t("ops.golden.unsure")}` : ""}{it.judgment?.origin === "import" ? ` · ${t("ops.golden.imported_tag")}` : ""}</span>
          </div>
          <ReviewCard title={it.title} evidence={<Evidence it={it} />} status={status(it)}
            onApprove={() => decide("confirmed")} onDiscard={() => decide("rejected")} onUndo={() => takeBack(it)} />
          {it.judgment?.note ? <p className="text-xs text-fg-secondary">{t("ops.golden.note", { note: it.judgment.note })}</p> : null}
          <TextField label={t("ops.note")} value={note} onValueChange={({ value }) => setNote(value)} inputProps={{ maxLength: 500 }} />
          {judge.error ? <InlineMessage tone="danger">{describeError(judge.error)}</InlineMessage> : null}
          {undo.error ? <InlineMessage tone="danger">{describeError(undo.error)}</InlineMessage> : null}
          <div className="flex flex-wrap gap-2">
            <Button onClick={() => move(at - 1)} disabled={at === 0}>← {t("ops.prev")}</Button>
            <Button onClick={() => decide("unsure")} disabled={judge.isPending} aria-keyshortcuts="s">{t("ops.golden.unsure")}</Button>
            <Button onClick={() => move(at + 1)} disabled={at >= items.length - 1}>{t("ops.next")} →</Button>
          </div>
          <p className="text-xs text-fg-muted">{t("ops.golden.keys")}</p>
        </section>
      )}
    </div>
  );
}

/** 설정 > 평가의 "판정 큐": 하네스가 뽑은 표본을 한 장씩 사람이 판정해 골든 세트를 채운다(단독판만). */
export function GoldenSection({ ws }: { ws: string }) {
  const t = useT();
  const witems = isWitems();
  const queue = useGoldenQueue(ws, !witems);
  return (
    <section aria-labelledby="golden-heading" className="flex flex-col gap-3">
      <h2 id="golden-heading" className="text-base">{t("ops.golden.heading")}</h2>
      {__WITEMS__ && witems ? <p className="text-sm text-fg-secondary">{t("ops.golden.mac_only")}</p>
        : queue.isLoading ? <ListSkeleton rows={3} />
        : queue.error ? <ErrorState onRetry={() => void queue.refetch()} description={describeError(queue.error)} />
        : queue.data ? (
          <>
            <Queue ws={ws} q={queue.data} />
            <div className="flex flex-wrap items-end gap-4">
              <Button asChild variant="ghost"><a href={goldenExportUrl(ws)} download><Download className="h-4 w-4" aria-hidden="true" />{t("ops.golden.export")}</a></Button>
              <ImportButton ws={ws} />
            </div>
          </>
        ) : null}
    </section>
  );
}
