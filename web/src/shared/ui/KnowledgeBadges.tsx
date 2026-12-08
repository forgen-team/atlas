import type { CardKind, Grade, ReviewStatus } from "@/src/shared/api/knowledge";
import { useT } from "@/src/shared/i18n";
import { cn } from "@/src/shared/lib/cn";
import { GRADES, KIND_LABELS, STATUS_LABELS } from "@/src/shared/lib/knowledge-labels";

const GRADE_TONE: Record<Grade, string> = {
  code: "text-fg font-semibold",
  doc: "text-fg-secondary",
  inferred: "text-fg-muted",
  unknown: "text-warning",
};

/** 근거 등급 표시: 기호(●◐○?) + 이름. compact 면 기호만 보이고 이름은 스크린 리더·툴팁으로. */
export function GradeBadge({ grade, compact }: { grade: Grade; compact?: boolean }) {
  const t = useT();
  const g = GRADES[grade];
  return (
    <span className={cn("inline-flex shrink-0 items-center gap-1 text-sm", GRADE_TONE[grade])} title={t("common.grade.title", { grade: g.label })}>
      <span aria-hidden="true">{g.mark}</span>
      <span className={compact ? "sr-only" : undefined}>{compact ? t("common.grade.sr", { grade: g.label }) : g.label}</span>
    </span>
  );
}

const STATUS_TONE: Record<ReviewStatus, string> = {
  unreviewed: "border-line text-fg-secondary",
  confirmed: "border-success bg-success-subtle text-success",
  auto_confirmed: "border-dashed border-success text-success",
  rejected: "border-danger bg-danger-subtle text-danger",
  asked: "border-line-strong text-fg",
  needs_recheck: "border-warning bg-warning-subtle text-warning",
  orphaned: "border-line text-fg-muted line-through",
};

/** 사람 확인 상태 칩 — 등급과 다른 축이라 모양(테두리 칩)도 다르게. */
export function StatusChip({ status }: { status: ReviewStatus }) {
  const t = useT();
  return (
    <span className={cn("inline-flex h-6 shrink-0 items-center border px-2 text-xs", STATUS_TONE[status])}>
      <span className="sr-only">{t("common.status.sr")} </span>{STATUS_LABELS[status]}
    </span>
  );
}

export function KindBadge({ kind }: { kind: CardKind }) {
  return <span className="inline-flex h-6 shrink-0 items-center bg-canvas-subtle px-2 text-xs text-fg-secondary">{KIND_LABELS[kind]}</span>;
}

/** 근거끼리 모순(설계 §4.4 conflict) — 숨기지 않고 보인다. */
export function ConflictMark() {
  const t = useT();
  return <span className="inline-flex h-6 shrink-0 items-center bg-danger-subtle px-2 text-xs font-medium text-danger">⚠ {t("common.conflict")}</span>;
}

/** 사람이 확인했는지 — 확인됨(confirmed)만 확인된 것, 나머지(확인 전·자동 확인·물어봄·근거 바뀜)는 확인 전 후보. */
export function isConfirmed(status: string | undefined): boolean {
  return status === "confirmed";
}

/** 확인 전 배지 — 카드·정책·용어·질문·영역·평가 문항에서 같은 모양으로 쓴다(설계 §12.1). */
export function CandidateBadge({ label }: { label?: string }) {
  const t = useT();
  return (
    <span className="inline-flex h-5 shrink-0 items-center border border-dashed border-warning px-2 text-xs text-warning" title={t("common.candidate.title")}>
      {label ?? t("common.status.unreviewed")}
    </span>
  );
}
