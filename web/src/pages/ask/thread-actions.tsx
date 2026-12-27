import { useMemo } from "react";
import { Button } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { notify } from "@/src/shared/lib/notice";
import { t, tIn, useT, type Lang } from "@/src/shared/i18n";
import { commitsIn } from "@/src/shared/lib/people";
import { locationLabel } from "@/src/pages/knowledge/EvidenceView";
import type { PageAction } from "@/src/shared/lib/screen-chrome";
import { fetchThreadMarkdown, useSaveCard, type Pack, type Thread, type Turn, type Unknown } from "./api";
import type { UnknownAction } from "./TurnView";

async function copyText(text: string, done: string, failed: string) {
  try {
    await navigator.clipboard.writeText(text);
    notify(done);
  } catch (err) {
    console.warn("atlas: copy failed", err);
    notify(`${failed} ${describeError(err)}`, "error");
  }
}

/** `대화 복사`: 대화 마크다운을 클립보드에(옛 `대화 내보내기`, 재설계 §2-7 낱말 — 복사 = 클립보드). */
async function copyThread(ws: string, threadId: string) {
  try {
    await copyText(await fetchThreadMarkdown(ws, threadId), t("ask.copy.done"), t("ask.copy.failed"));
  } catch (err) {
    console.warn("atlas: thread markdown failed", err);
    notify(t("ask.copy.failed_with", { error: describeError(err) }), "error");
  }
}

/** 카드로 저장할 차례: 아직 저장하지 않은, 검증된 주장이 있는 마지막 질문. */
function saveTarget(thread: Thread | undefined): Turn | undefined {
  return [...(thread?.turns ?? [])].reverse().find((t) => !t.cardId && (t.answer?.claims ?? []).length > 0);
}

/**
 * 대화 페이지 동작(재설계 §2-7): S = `카드로 저장`(plus) · `대화 복사` · `대화 삭제`(위험, 확인 창).
 * W = `대화 복사` 만 — 실행할 수 없는 동작은 목록에서 빼고 답 끝에 이유 한 줄을 둔다.
 */
export function useThreadActions(ws: string, thread: Thread | undefined, readOnly: boolean, onDelete: () => void | Promise<void>): PageAction[] {
  const t = useT();
  const save = useSaveCard(ws, thread?.id ?? "");
  const target = saveTarget(thread);
  return useMemo(() => {
    if (!thread) { return []; }
    const copy: PageAction = { id: "copy", label: t("ask.copy.label"), kind: "more", icon: "copy", onSelect: () => void copyThread(ws, thread.id) };
    if (readOnly) { return [copy]; }
    const list: PageAction[] = [];
    if (target) {
      list.push({ id: "save-card", label: t("ask.save.label"), icon: "plus", onSelect: () => save.mutate(target.id, {
        onSuccess: (r) => notify((r.questions ?? []).length > 0 ? t("ask.save.done_questions", { count: (r.questions ?? []).length }) : t("ask.save.done")),
        onError: (err) => notify(t("ask.save.failed", { error: describeError(err) }), "error"),
      }) });
    }
    list.push(copy, { id: "delete", label: t("ask.delete.confirm"), danger: true, onSelect: () => void onDelete() });
    return list;
  }, [t, thread, target, save, ws, readOnly, onDelete]);
}

/** 답의 언어: 질문에 한글이 있으면 한국어(서버가 답을 질문 언어로 쓴다). */
export function answerLang(text: string): Lang {
  return /[\uac00-\ud7a3]/.test(text) ? "ko" : "en";
}

/**
 * 담당자에게 보낼 모름 한 항목(화면 순서): 질문, 본 근거(파일:줄), 빠진 것, 다음에 볼 곳, 물어볼 사람 — 있는 줄만.
 * 줄 이름은 화면 언어가 아니라 답 언어를 따른다(값과 같은 언어).
 */
export function unknownText(u: Unknown, pack?: Pack): string {
  const lang = answerLang(u.question);
  const label = (key: Parameters<typeof tIn>[1]) => tIn(lang, key);
  const lines = [u.question];
  const seen = (u.evidenceIds ?? []).map((ref) => {
    const item = pack?.items?.find((it) => it.ref === ref);
    return item ? locationLabel(item.evidence) : ref;
  });
  if (seen.length > 0) { lines.push(`${label("ask.unknowns.seen")}: ${seen.join(", ")}`); }
  if (u.missing) { lines.push(`${label("ask.unknowns.missing")}: ${u.missing}`); }
  if ((u.lookNext ?? []).length > 0) { lines.push(`${label("ask.unknowns.look_next")}: ${(u.lookNext ?? []).join(", ")}`); }
  const who = (u.askWho ?? []).map((p) => (p.window && p.commits ? `${p.name} (${commitsIn(p.window, p.commits, lang)})` : p.name));
  if (who.length > 0) { lines.push(`${label("ask.unknowns.ask_who")}: ${who.join(", ")}`); }
  return lines.join("\n");
}

/** 답의 "모름" 행 동작(재설계 §2-6, N12): 어디서나 [복사](담당자에게 보낼 질문) 하나. */
export function useUnknownAction(): (turn: Turn) => UnknownAction {
  const t = useT();
  return (turn) => function copyUnknown(u) {
    return <Button size="sm" onClick={() => void copyText(unknownText(u, turn.pack), t("ask.unknown.copied"), t("ask.unknown.copy_failed"))}>{t("ask.unknown.copy")}</Button>;
  };
}
