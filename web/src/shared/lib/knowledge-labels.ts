import type { CardKind, Grade, ReviewStatus, Verdict } from "@/src/shared/api/knowledge";
import { t } from "@/src/shared/i18n";
import { labelsOf } from "./labels-of";

/** 카드 종류(설계 §4.3) — 칩 순서도 이 순서. */
export const KIND_LABELS: Record<CardKind, string> = labelsOf({
  policy: "common.kind.policy",
  term: "common.kind.term",
  decision: "common.kind.decision",
  tacit: "common.kind.tacit",
  question: "common.kind.question",
  system: "common.kind.system",
});
export const KINDS = Object.keys(KIND_LABELS) as CardKind[];
/** 지식 › 전체의 종류 칩(재설계 §3-3, 9 → 5; `사람`·`위험` 은 만드는 곳이 없어 뺐다): `질문` 은 물어볼 것 탭, `시스템` 은 코드 대상이 맡는다. */
export const KNOWLEDGE_KINDS: CardKind[] = ["policy", "term", "decision", "tacit"];

/** 근거 등급(설계 §4.4): 기호 + 이름. 기호만으로 뜻을 전하지 않도록 이름을 늘 같이 쓴다. */
export const GRADES: Record<Grade, { mark: string; label: string }> = {
  code: { mark: "●", get label() { return t("common.grade.code"); } },
  doc: { mark: "◐", get label() { return t("common.grade.doc"); } },
  inferred: { mark: "○", get label() { return t("common.grade.inferred"); } },
  unknown: { mark: "?", get label() { return t("common.grade.unknown"); } },
};
export const GRADE_ORDER: Grade[] = ["code", "doc", "inferred", "unknown"];

/** 확인 상태(설계 §4.5, 재설계 atlas.md §9-2 낱말) — 등급과 다른 축. */
export const STATUS_LABELS: Record<ReviewStatus, string> = labelsOf({
  unreviewed: "common.status.unreviewed",
  confirmed: "common.status.confirmed",
  auto_confirmed: "common.status.auto_confirmed",
  rejected: "common.status.rejected",
  asked: "common.status.asked",
  needs_recheck: "common.status.needs_recheck",
  orphaned: "common.status.orphaned",
});
export const STATUS_ORDER = Object.keys(STATUS_LABELS) as ReviewStatus[];

/** 판정 이름(atlas.md §9-2, 정책 23 §4): 맞아요·틀려요 + ⋯ 고쳐서 맞아요·물어볼 것에 넣기. 모르겠음은 화면에서 쓰지 않는다(서버 값으로만 남음). */
export const VERDICT_LABELS: Record<Verdict, string> = labelsOf({
  confirmed: "common.verdict.confirmed",
  rejected: "common.verdict.rejected",
  asked: "common.verdict.asked",
  unsure: "common.verdict.unsure",
  undo: "common.verdict.undo",
});

/** 판정할 수 있는 상태(카드 상세에 [맞아요] ⋯ [틀려요]를 보인다 — 자동 확인도 사람이 고칠 수 있다) */
export function isOpenStatus(status: ReviewStatus): boolean {
  return canVerdict(status, "confirmed");
}

/** 상태를 바꾸는 판정(되돌릴 수 있는 것) */
export function changesStatus(verdict: Verdict): boolean {
  return verdict === "confirmed" || verdict === "rejected" || verdict === "asked";
}

/** 상태별로 고를 수 있는 판정(internal/cards/status.go 의 상태 기계와 같다). 모르겠음은 상태를 바꾸지 않아 늘 된다. */
const ALLOWED: Record<ReviewStatus, Verdict[]> = {
  unreviewed: ["confirmed", "rejected", "asked", "unsure"],
  auto_confirmed: ["confirmed", "rejected", "asked", "unsure"],
  asked: ["confirmed", "rejected", "unsure"],
  needs_recheck: ["confirmed", "rejected", "unsure"],
  confirmed: ["unsure"],
  rejected: ["unsure"],
  orphaned: ["unsure"],
};

export function canVerdict(status: ReviewStatus, verdict: Verdict): boolean {
  return ALLOWED[status].includes(verdict);
}

const EVIDENCE_KINDS: Record<string, string> = labelsOf({
  code_span: "common.evidence.code_span",
  commit: "common.evidence.commit",
  pr: "common.evidence.pr",
  pr_comment: "common.evidence.pr_comment",
  issue: "common.evidence.issue",
  issue_comment: "common.evidence.issue_comment",
  doc_section: "common.evidence.doc_section",
  slack_thread: "common.evidence.slack_thread",
  metric: "common.evidence.metric",
  human: "common.evidence.human",
});

export function evidenceKindLabel(kind: string): string {
  return EVIDENCE_KINDS[kind] ?? kind;
}

const RECHECK_REASONS: Record<string, string> = labelsOf({
  span_changed: "common.recheck.span_changed",
  doc_changed: "common.recheck.doc_changed",
  grade_dropped: "common.recheck.grade_dropped",
  evidence_orphaned: "common.recheck.evidence_orphaned",
  orphaned: "common.recheck.orphaned",
  reextract: "common.recheck.reextract",
});

export function recheckReasonLabel(reason: string): string {
  return RECHECK_REASONS[reason] ?? reason;
}

const RELS: Record<string, string> = labelsOf({
  implements: "common.rel.implements",
  explains: "common.rel.explains",
  owns: "common.rel.owns",
  risk_of: "common.rel.risk_of",
  term_of: "common.rel.term_of",
  asks_about: "common.rel.asks_about",
});

export function relLabel(rel: string): string {
  return RELS[rel] ?? rel;
}

/** "규칙 5개(확인 2 · 확인 전 3)" — 확인된 것과 확인 전 후보를 늘 나눠 말한다(설계 §12.1). */
export function policyCountLabel(total: number, confirmed: number | undefined): string {
  if (total === 0) { return t("common.policy_count.none"); }
  const done = confirmed ?? 0;
  return t("common.policy_count", { count: total, done, todo: total - done });
}

/**
 * 규칙 제목에서 앞머리 코드 이름을 뺀다: "receipt.detail 수정: 「…」 안내" → "수정: 「…」 안내".
 * 사람이 읽는 문구(「…」 또는 " — " 뒤)가 있을 때만 — 없으면 코드 이름이 유일한 단서라 그대로 둔다.
 */
export function plainRuleTitle(title: string): string {
  const m = /^[A-Za-z0-9_.\-/]+(?: [A-Za-z0-9_.\-/]+)* (?=[가-힣])(.*)$/.exec(title);
  if (!m) { return title; }
  const rest = m[1];
  return /「.*[가-힣].*」| — .*[가-힣]/.test(rest) ? rest : title;
}
