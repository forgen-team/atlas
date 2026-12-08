import { Fragment } from "react";
import { cn } from "@/src/shared/lib/cn";
import { useT } from "@/src/shared/i18n";

/** 첫 수집 진행 단계 한 줄(시안 .pipe): 끝난 단계 · 지금 단계(굵게) · 남은 단계를 → 로 잇는다. */
export function CollectorProgress({ stages, current }: { stages: string[]; current: number }) {
  const t = useT();
  return (
    <ol role="status" aria-label={t("today.progress")} className="flex flex-wrap items-center gap-2 text-sm">
      {stages.map((s, i) => (
        <Fragment key={s}>
          {i > 0 ? <li aria-hidden="true" className="text-fg-muted">→</li> : null}
          <li aria-current={i === current ? "step" : undefined}
            className={cn(i < current ? "text-fg-secondary" : i === current ? "font-semibold text-accent-text" : "text-fg-muted")}>
            {s}
          </li>
        </Fragment>
      ))}
    </ol>
  );
}
