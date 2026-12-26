import type { ReactNode } from "react";
import { BoxLine, InlineMessage } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";

/**
 * 읽기 전용 자리 표시(재설계 §2-6, 정책 23 §2): 쓰기 동작이 놓일 자리에 "읽기 전용 + 이유 한 줄".
 * 그 자리(섹션·패널)마다 한 번만 둔다 — 버튼마다 반복하지 않는다.
 * inBox: 오늘 상자·묶음 바로 안에 둘 때 — 키트 상자 줄(BoxLine role=note)로 그려 좌우 여백을 상자가 정한다(policy/10 §2-1).
 */
export function ReadOnlyNote({ children, inBox = false }: { children: ReactNode; inBox?: boolean }) {
  const t = useT();
  const body = <><span className="font-medium text-fg">{t("common.read_only.label")}</span> <span>{children}</span></>;
  if (inBox) { return <BoxLine role="note">{body}</BoxLine>; }
  return (
    <div role="note" data-read-only="">
      <InlineMessage tone="neutral">{body}</InlineMessage>
    </div>
  );
}
