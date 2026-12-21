import { useState, type ReactNode } from "react";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";

/** 접힌 원문이 보여 주는 줄 수 — 위 여백 0.5rem + leading-5 줄 이만큼이 max-h-[15.5rem] 이라 마지막 줄이 반만 보이지 않는다. */
export const QUOTE_LINES = 12;

/**
 * 근거 원문(코드). 길면 처음 QUOTE_LINES 줄만 보이고 [전체 N줄 보기]로 펼친다 — 안쪽 스크롤 상자에 잘려 끝을 못 보는 일이 없게.
 * children 은 강조를 입힌 같은 글(없으면 text 그대로).
 */
export function CodeQuote({ text, children, className }: { text: string; children?: ReactNode; className?: string }) {
  const t = useT();
  const [full, setFull] = useState(false);
  const lines = text.replace(/\n$/, "").split("\n").length;
  const long = lines > QUOTE_LINES;
  return (
    <div className="flex min-w-0 flex-col items-start gap-1">
      <pre className={cn("w-full whitespace-pre-wrap break-words p-2 font-mono text-xs leading-5 text-fg", long && !full ? "max-h-[15.5rem] overflow-hidden pb-0" : "", className)}>
        {children ?? text}
      </pre>
      {long ? (
        <button type="button" aria-expanded={full} onClick={() => setFull((v) => !v)}
          className={cn("text-xs text-accent-text underline-offset-2 hover:underline", focusRing)}>
          {full ? t("common.code.less") : t("common.code.all", { count: lines })}
        </button>
      ) : null}
    </div>
  );
}
