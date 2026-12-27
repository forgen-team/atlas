import { useState, type FormEvent, type KeyboardEvent } from "react";
import { Button } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import type { AskRequest } from "./api";

const MAX = 2000;
const MAX_ROWS = 6;

/** 보내기 단축키 글자 — 맥 ⌘Enter, 그 밖 Ctrl+Enter(키트 commandHotkeyLabel 과 같은 판별). 첫 화면 StartPanel 이 쓴다. */
export function sendKeyLabel(): string {
  const mac = typeof navigator !== "undefined" && /Mac|iPhone|iPad/.test(navigator.platform || navigator.userAgent);
  return mac ? "⌘Enter" : "Ctrl+Enter";
}

/**
 * 질문 입력(시안 v2): 기능 페이지 위 묻기 창(features/AskBar)처럼 한 줄 + [묻기].
 * Enter 는 보내기, Shift+Enter 는 줄바꿈(줄이 늘면 칸도 MAX_ROWS 줄까지 자란다). 한글 조합 중 Enter 는 보내지 않는다.
 * 노이즈는 설정 › 노이즈 빼기 한 곳(켜져 있으면 도구줄 칩).
 */
export function AskForm({ busy, followUp, onAsk }: { busy: boolean; followUp?: boolean; onAsk: (req: AskRequest) => void }) {
  const t = useT();
  const [question, setQuestion] = useState("");
  const ready = question.trim().length > 0 && !busy;
  const label = followUp ? t("ask.form.follow_up") : t("ask.form.question");

  function submit(event?: FormEvent) {
    event?.preventDefault();
    if (!ready) { return; }
    onAsk({ question: question.trim() });
    setQuestion("");
  }

  function onKeyDown(e: KeyboardEvent<HTMLTextAreaElement>) {
    if (e.key !== "Enter" || e.shiftKey || e.nativeEvent.isComposing) { return; }
    e.preventDefault();
    submit();
  }

  return (
    <form aria-label={followUp ? t("ask.form.follow_up") : t("ask.form.label")} onSubmit={submit} className="atlas-oneline flex w-full items-end gap-2">
      <textarea value={question} aria-label={label} placeholder={label} maxLength={MAX}
        rows={Math.min(MAX_ROWS, question.split("\n").length)}
        onChange={(e) => setQuestion(e.target.value.slice(0, MAX))} onKeyDown={onKeyDown}
        className={cn("min-h-10 min-w-0 flex-1 resize-none border border-line-strong bg-canvas px-3 py-2 text-sm leading-6 text-fg placeholder:text-fg-muted", focusRing)} />
      <Button type="submit" variant="primary" disabled={!ready}>{t("ask.form.submit")}</Button>
    </form>
  );
}
