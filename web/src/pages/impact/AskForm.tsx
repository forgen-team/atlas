import { useEffect, useState, type FormEvent } from "react";
import { Button, Checkbox, Chip, InlineMessage, TextField } from "@forgen-team/ui";
import type { ImpactInput } from "@/src/pages/code/impact/api";
import { useSources } from "@/src/shared/api/atlas";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { useReadOnly } from "@/src/shared/lib/read-only";
import { useAsk, type AskTurn } from "./api";
import { BranchPicker, PRPicker, type BranchValue } from "./InputPickers";

/** 붙인 대상: 영향 분석 입력과 화면에 보일 이름. */
export interface Attached {
  input: ImpactInput;
  label: string;
}

export function PredictionField({ on, text, onToggle, onText }: { on: boolean; text: string; onToggle: (v: boolean) => void; onText: (v: string) => void }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      <Checkbox label={t("impact.input.predict")} checked={on} onCheckedChange={(checked) => onToggle(checked)} />
      {on ? (
        <TextField multiline label={t("impact.input.predict_label")} value={text} onValueChange={({ value }) => onText(value)} textareaProps={{ rows: 2 }}
          placeholder={t("impact.input.predict_placeholder")} />
      ) : null}
    </div>
  );
}

/** 붙인 대상은 작업 공간마다 이 탭에 남긴다 — 묻고 스레드로 갔다 돌아와도 같은 브랜치·PR 로 이어 물을 수 있게. */
const attachKey = (ws: string) => `atlas.impact.attach:${ws}`;

function readAttached(ws: string): Attached | null {
  try {
    const raw = sessionStorage.getItem(attachKey(ws));
    const a = raw ? (JSON.parse(raw) as Partial<Attached>) : null;
    return a?.input && typeof a.label === "string" ? (a as Attached) : null;
  } catch {
    return null; // 저장소를 못 쓰거나 깨진 값: 붙인 대상 없이 시작
  }
}

function keepAttached(ws: string, a: Attached | null) {
  try {
    if (a) { sessionStorage.setItem(attachKey(ws), JSON.stringify(a)); } else { sessionStorage.removeItem(attachKey(ws)); }
  } catch {
    // 저장소를 못 쓰면 이 화면 안에서만 붙어 있다
  }
}

/** 브랜치 붙이기: 저장소 → 바꾼 쪽 · 기준(비우면 저장소의 기본 브랜치) → [붙이기]. */
function BranchAttach({ ws, fromMac, onAttach, onCancel }: { ws: string; fromMac: boolean; onAttach: (a: Attached) => void; onCancel: () => void }) {
  const t = useT();
  const sources = useSources(ws).data ?? [];
  const [value, setValue] = useState<BranchValue>({ source: "", base: "", head: "" });
  const only = sources.length === 1 ? sources[0].id : "";
  useEffect(() => { // 저장소가 하나뿐이면 고를 것 없이 미리 고른다
    if (only) { setValue((v) => (v.source ? v : { ...v, source: only })); }
  }, [only]);
  const head = value.head.trim();
  const base = value.base.trim();
  const attach = () => {
    const repo = sources.find((s) => s.id === value.source)?.name ?? value.source;
    onAttach({
      input: { kind: "diff", source: value.source, ...(base ? { base } : {}), head },
      label: t("impact.ask.branch_label", { repo, head, base: base || t("impact.ask.default_base") }),
    });
  };
  return (
    <section aria-label={t("impact.ask.attach_branch")} className="flex min-w-0 flex-col gap-3 border border-line p-3">
      <BranchPicker ws={ws} value={value} fromMac={fromMac} onChange={setValue} />
      <div className="flex flex-wrap gap-2">
        <Button size="sm" variant="secondary" disabled={!value.source || !head} onClick={attach}>{t("impact.ask.attach")}</Button>
        <Button size="sm" variant="ghost" onClick={onCancel}>{t("impact.ask.cancel")}</Button>
      </div>
    </section>
  );
}

/** PR 붙이기: 수집된 PR 을 눌러 바로 붙인다. */
function PRAttach({ ws, onAttach, onCancel }: { ws: string; onAttach: (a: Attached) => void; onCancel: () => void }) {
  const t = useT();
  return (
    <section aria-label={t("impact.ask.attach_pr")} className="flex min-w-0 flex-col gap-3 border border-line p-3">
      <PRPicker ws={ws} value={null} onChange={(pr, repo, title) => onAttach({ input: { kind: "pr", pr, source: repo }, label: t("impact.ask.pr_label", { number: pr, title }) })} />
      <div>
        <Button size="sm" variant="ghost" onClick={onCancel}>{t("impact.ask.cancel")}</Button>
      </div>
    </section>
  );
}

/**
 * 변경 영향 묻기(2026-12-09 오너): 자연어 한 칸 + 선택으로 [PR 붙이기] [브랜치 붙이기] + 내 예상 먼저 쓰기 → [묻기].
 * 대상을 붙이지 않으면 서버가 질문에서 기능·코드를 찾는다. Witems 사본에 붙인 브랜치·PR 은 맥이 분석해 올린다.
 */
export function AskForm({ ws, onAsked }: { ws: string; onAsked: (turn: AskTurn) => void }) {
  const t = useT();
  const ask = useAsk(ws);
  const readOnly = useReadOnly();
  const viaMac = __WITEMS__ && readOnly;
  const [question, setQuestion] = useState("");
  const [attached, setAttachedState] = useState<Attached | null>(() => readAttached(ws));
  const setAttached = (a: Attached | null) => {
    setAttachedState(a);
    keepAttached(ws, a);
  };
  const [picking, setPicking] = useState<"branch" | "pr" | null>(null);
  const [predict, setPredict] = useState(true);
  const [prediction, setPrediction] = useState("");
  const ready = question.trim() !== "" && !ask.isPending;
  const pick = (a: Attached) => {
    setAttached(a);
    setPicking(null);
  };
  function submit(event: FormEvent) {
    event.preventDefault();
    if (!ready) { return; }
    const p = predict && prediction.trim() ? prediction.trim() : undefined;
    ask.mutate({ question: question.trim(), ...(p ? { prediction: p } : {}), ...(attached ? { attach: attached.input } : {}) }, { onSuccess: onAsked });
  }
  return (
    <form onSubmit={submit} aria-label={t("impact.ask.form")} className="flex min-w-0 flex-col gap-4">
      <TextField multiline label={t("impact.ask.question")} value={question} onValueChange={({ value }) => setQuestion(value)}
        placeholder={t("impact.ask.placeholder")} textareaProps={{ rows: 3 }} />
      {attached ? (
        <div className="flex min-w-0 flex-col gap-1">
          <ul aria-label={t("impact.ask.attached")} className="flex flex-wrap gap-2">
            <li className="max-w-full">
              <Chip onRemove={() => setAttached(null)} removeLabel={t("impact.ask.detach", { label: attached.label })}>{attached.label}</Chip>
            </li>
          </ul>
          {viaMac ? <p className="text-xs text-fg-secondary">{t("impact.ask.mac_note")}</p> : null}
        </div>
      ) : picking === "branch" ? (
        <BranchAttach ws={ws} fromMac={viaMac} onAttach={pick} onCancel={() => setPicking(null)} />
      ) : picking === "pr" ? (
        <PRAttach ws={ws} onAttach={pick} onCancel={() => setPicking(null)} />
      ) : (
        <div role="group" aria-label={t("impact.ask.attach_group")} className="flex flex-wrap gap-2">
          <Button size="sm" variant="secondary" onClick={() => setPicking("pr")}>{t("impact.ask.attach_pr")}</Button>
          <Button size="sm" variant="secondary" onClick={() => setPicking("branch")}>{t("impact.ask.attach_branch")}</Button>
        </div>
      )}
      <PredictionField on={predict} text={prediction} onToggle={setPredict} onText={setPrediction} />
      {ask.error ? <InlineMessage tone="danger">{describeError(ask.error)}</InlineMessage> : null}
      <div>
        <Button type="submit" variant="primary" disabled={!ready}>{ask.isPending ? t("impact.ask.asking") : t("impact.ask.submit")}</Button>
      </div>
    </form>
  );
}
