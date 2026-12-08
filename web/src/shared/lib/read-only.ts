import { useAppMode } from "@/src/shared/api/app-mode";
import { labelsOf } from "./labels-of";

/**
 * 맥이 올린 읽기 전용 사본을 보는가(Witems 서버, 재설계 §2-6). 판정·카드 저장·설정 저장·삭제·수집은 막혀 있다.
 * 쓰기 동작 자리에는 숨기지 않고 ReadOnlyNote(읽기 전용 + 이유 한 줄)를 둔다. 모드를 못 읽으면 단독판으로 본다.
 */
export function useReadOnly(): boolean {
  const mode = useAppMode().data;
  return __WITEMS__ && (mode?.mode === "witems" || mode?.readOnly === true);
}

/** 이유 문구(정책 25 해요체) — 같은 말을 화면마다 다르게 쓰지 않게 모은다. */
export const READ_ONLY_REASON = labelsOf({
  verdict: "common.read_only.verdict",
  saveCard: "common.read_only.saveCard",
  answer: "common.read_only.answer",
  branch: "common.read_only.branch",
  settings: "common.read_only.settings",
  deleteData: "common.read_only.deleteData",
});

/** Witems 에만 있는 이유 — 공개 빌드(__WITEMS__ 꺼짐)에 문구가 남지 않게 따로 둔다. */
export const WITEMS_REASON = labelsOf({
  aiAccount: "witems.reason.aiAccount",
  followWitems: "witems.reason.followWitems",
  groups: "witems.reason.groups",
});
