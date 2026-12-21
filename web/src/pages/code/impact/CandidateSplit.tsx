import { useState, type ReactNode } from "react";
import { useIsWitemsMode } from "@/src/shared/api/app-mode";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";

/**
 * 확인된 것 먼저, 확인 전 후보는 "확인 전 N개 보기"로 접어 둔다(설계 §12.1).
 * 단독판(맥)은 확인된 것이 하나도 없으면 후보를 펼쳐 둔다(판정할 거리가 보여야 해서). Witems 사본은 늘 접어 둔다(판정은 맥에서).
 */
export function CandidateSplit<T>({ items, confirmed, render, label, className, quiet }: {
  items: T[];
  confirmed: (item: T) => boolean;
  render: (items: T[]) => ReactNode;
  /** 목록 이름(접근성) — 예: "카드" */
  label: string;
  className?: string;
  /** 같은 목록이 화면에 여러 번 반복될 때: 확인된 것이 없다는 안내 문장을 빼고 「확인 전 N개 보기」만 둔다 */
  quiet?: boolean;
}) {
  const witems = useIsWitemsMode();
  const done = items.filter((it) => confirmed(it));
  const open = items.filter((it) => !confirmed(it));
  const [shown, setShown] = useState<boolean | null>(null);
  const expanded = shown ?? (!witems && done.length === 0);
  const t = useT();
  return (
    <div className={cn("flex flex-col gap-2", className)}>
      {done.length > 0 ? render(done) : quiet && open.length > 0 ? null : (
        <p className="text-xs text-fg-muted">{t("code.candidate.none", { label })}{__WITEMS__ && witems ? t("code.candidate.witems") : "."}</p>
      )}
      {open.length > 0 ? (
        <>
          <button type="button" aria-expanded={expanded} onClick={() => setShown(!expanded)}
            className={cn("self-start text-sm text-accent-text hover:underline", focusRing)}>
            {t(expanded ? "code.candidate.hide" : "code.candidate.show", { count: open.length })}
          </button>
          {expanded ? render(open) : null}
        </>
      ) : null}
    </div>
  );
}
