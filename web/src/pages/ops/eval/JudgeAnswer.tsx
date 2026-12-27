import type { PackItem } from "@/src/pages/ask/api";
import { Chip } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { evidenceKindLabel } from "@/src/shared/lib/knowledge-labels";
import { GradeBadge } from "@/src/shared/ui/KnowledgeBadges";
import type { EvalResult, Judgment } from "./api";

type Tri = boolean | null;

/** 세 값(미정·예·아니오) 토글 — 같은 쪽을 다시 누르면 미정. */
function Toggle({ label, value, yes, no, onChange }: { label: string; value: Tri; yes: string; no: string; onChange: (v: Tri) => void }) {
  const btn = (on: boolean, text: string) => (
    <Chip selected={value === on} onSelectedChange={(next) => onChange(next ? on : null)}>{text}</Chip>
  );
  return (
    <div role="group" aria-label={label} className="flex shrink-0 gap-1">
      {btn(true, yes)}
      {btn(false, no)}
    </div>
  );
}

function EvidenceLine({ item, claim, j, onChange }: { item: PackItem | undefined; claim: number; j: Judgment; onChange: (j: Judgment) => void }) {
  const t = useT();
  if (!item) { return null; }
  const found = j.evidence.find((e) => e.claim === claim && e.ref === item.ref);
  const set = (v: Tri) => {
    const rest = j.evidence.filter((e) => !(e.claim === claim && e.ref === item.ref));
    onChange({ ...j, evidence: v === null ? rest : [...rest, { claim, ref: item.ref, supports: v }] });
  };
  return (
    <li className="flex flex-col gap-1 py-1.5 fold:flex-row fold:items-start fold:justify-between fold:gap-3">
      <details className="min-w-0 text-xs">
        <summary className="cursor-pointer break-all text-fg-secondary">{item.ref} · {evidenceKindLabel(item.evidence.kind)} · {item.label}</summary>
        <pre className="mt-1 max-h-40 overflow-auto whitespace-pre-wrap rounded bg-canvas-hover p-2 text-fg">{item.evidence.quote}</pre>
      </details>
      <Toggle label={t("ops.answer.supports_label", { ref: item.ref })} value={found ? found.supports : null} yes={t("ops.answer.supports")} no={t("ops.answer.not")} onChange={set} />
    </li>
  );
}

/** atlas 답(검증된 문장 + 근거) 또는 근거 묶음 — 문장 맞음/틀림, 근거마다 뒷받침함/아님. */
export function JudgeAnswer({ result, j, onChange }: { result: EvalResult; j: Judgment; onChange: (j: Judgment) => void }) {
  const t = useT();
  const turn = result.turn;
  if (!turn) { return <p className="text-sm text-danger">{result.error ? t("ops.answer.missing_with", { error: result.error }) : t("ops.answer.missing")}</p>; }
  const find = (ref: string) => (turn.pack.items ?? []).find((it) => it.ref === ref);
  const claims = turn.answer?.mode === "llm" ? turn.answer.claims ?? [] : [];
  if (claims.length === 0) {
    const pack = turn.pack.items ?? [];
    return (
      <div className="flex flex-col gap-1">
        <p className="text-xs text-fg-secondary">
          {turn.answer?.mode === "llm" ? t("ops.answer.llm_unknown") : t("ops.answer.pack_only")} {t("ops.answer.judge_pack", { count: pack.length })}
        </p>
        <ul aria-label={t("ops.answer.pack")} className="flex flex-col divide-y divide-line-subtle">
          {pack.map((it) => <EvidenceLine key={it.ref} item={it} claim={-1} j={j} onChange={onChange} />)}
        </ul>
      </div>
    );
  }
  const setClaim = (index: number, v: Tri) => {
    const rest = j.claims.filter((c) => c.index !== index);
    onChange({ ...j, claims: v === null ? rest : [...rest, { index, correct: v }] });
  };
  return (
    <ol aria-label={t("ops.answer.atlas")} className="flex flex-col gap-3">
      {claims.map((c, i) => (
        <li key={i} className="flex flex-col gap-1 rounded-md border border-line p-2">
          <div className="flex flex-col gap-1 fold:flex-row fold:items-start fold:justify-between fold:gap-3">
            <span className="text-sm text-fg"><GradeBadge grade={c.grade} compact /> {c.text}</span>
            <Toggle label={t("ops.answer.claim_label", { n: i + 1 })} value={j.claims.find((x) => x.index === i)?.correct ?? null} yes={t("ops.correctness.correct")} no={t("ops.correctness.wrong")} onChange={(v) => setClaim(i, v)} />
          </div>
          <ul className="flex flex-col divide-y divide-line-subtle pl-2">
            {(c.evidence ?? []).map((ce) => <EvidenceLine key={ce.ref} item={find(ce.ref)} claim={i} j={j} onChange={onChange} />)}
          </ul>
        </li>
      ))}
    </ol>
  );
}
