import { t } from "@/src/shared/i18n";
import { labelsOf } from "@/src/shared/lib/labels-of";
import type { Correctness, ItemType, MetricStatus } from "./api";

export const TYPE_ORDER: ItemType[] = ["flow", "policy", "impact", "history", "owner", "trap"];

export const TYPE_LABELS: Record<ItemType, string> = labelsOf({
  flow: "ops.type.flow",
  policy: "ops.type.policy",
  impact: "ops.type.impact",
  history: "ops.type.history",
  owner: "ops.type.owner",
  trap: "ops.type.trap",
});

export const STATUS_LABELS: Record<MetricStatus, string> = labelsOf({
  pass: "ops.status.pass",
  fail: "ops.status.fail",
  pending: "ops.status.pending",
  na: "ops.status.na",
});

/** 합격선 대조 색(통과 초록·미달 빨강·대기 노랑·해당 없음 회색). */
export const STATUS_TONE: Record<MetricStatus, string> = {
  pass: "bg-success-subtle text-success",
  fail: "bg-danger-subtle text-danger",
  pending: "bg-warning-subtle text-warning",
  na: "bg-canvas-hover text-fg-secondary",
};

export const CORRECTNESS: Array<{ value: Exclude<Correctness, "">; label: string; key: string }> = [
  { value: "correct", get label() { return t("ops.correctness.correct"); }, key: "q" },
  { value: "partial", get label() { return t("ops.correctness.partial"); }, key: "w" },
  { value: "wrong", get label() { return t("ops.correctness.wrong"); }, key: "e" },
];

/** 여러 줄 입력 ↔ 목록(빈 줄 버림). */
export const toLines = (list: string[] | null | undefined) => (list ?? []).join("\n");
export const fromLines = (text: string) => text.split("\n").map((s) => s.trim()).filter(Boolean);

/** 자동 초안 문항(internal/eval draftNoteFormat "자동 초안 · 출처 … · 사람 확인 전") 중 사람이 아직 확인하지 않은 것 */
const DRAFT_TRAILER = " · 사람 확인 전";

export function isUnconfirmedDraft(note: string): boolean {
  return note.startsWith("자동 초안") && note.endsWith(DRAFT_TRAILER);
}

/** 확인함으로 표시할 때의 메모 — 끝의 "· 사람 확인 전"만 뗀다(출처는 남겨 같은 자료로 다시 초안을 만들지 않게). */
export function confirmedDraftNote(note: string): string {
  return isUnconfirmedDraft(note) ? note.slice(0, -DRAFT_TRAILER.length) : note;
}
