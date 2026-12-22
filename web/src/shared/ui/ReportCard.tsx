import { useState, type ReactNode, type Ref } from "react";
import { ChevronRight } from "lucide-react";
import { cn, focusRing } from "@/src/shared/lib/cn";

/**
 * 리포트 칸(2026-12-11 오너: "리포트처럼 뭔가 구분감이나 분리되어 있는 느낌으로 보여야"): 답의 덩어리마다 따로 칸을 페이지 위에 쌓는다(칸 사이 gap-3).
 * 바깥 모양은 기능 묶음 목록 카드(FeatureGroups)와 같은 테두리·면, 머리는 그 카드 머리(아래 선 · px-3 py-2), 안쪽 p-3.
 * 기능 답(ask)과 변경 영향(impact)이 같은 칸을 쓴다.
 */
export const reportCardClass = "flex min-w-0 flex-col border border-line bg-canvas-elevated";
const HEAD = "flex min-w-0 flex-wrap items-baseline justify-between gap-x-3 border-b border-line px-3 py-2";
const TITLE = "min-w-0 text-sm font-semibold text-fg";
/** 칸 안 소제목(칸 제목 text-sm 보다 한 단계 낮게) — 개수는 뒤에 `font-normal text-fg-muted` span. 기능 답·변경 영향 공통. */
export const REPORT_SUBHEAD_TEXT = "text-xs font-semibold text-fg-secondary";
/** 칸 테두리(1px×2)와 안쪽 여백(p-3 = 0.75rem×2) — 칸 바깥 폭을 재서 안쪽 목록의 폭을 셀 때 뺀다. */
export const REPORT_CARD_INSET = 2 + 24;

/** 칸 하나: 칸 머리(제목만 — 설명 문구 없음, 개수와 오른쪽 동작 하나는 둘 수 있다) + 안쪽. */
export function ReportCard({ title, count, action, children, bodyRef, className, ...data }: {
  title: string;
  count?: number | string;
  action?: ReactNode;
  children: ReactNode;
  bodyRef?: Ref<HTMLDivElement>;
  className?: string;
} & { [key: `data-${string}`]: string | undefined }) {
  return (
    <section aria-label={title} className={cn(reportCardClass, className)} {...data}>
      <header className={HEAD}>
        <h3 className={TITLE}>{title}{count != null ? <span className="ml-2 font-normal text-fg-muted tabular-nums">{count}</span> : null}</h3>
        {action}
      </header>
      <div ref={bodyRef} className="flex min-w-0 flex-col gap-2 p-3">{children}</div>
    </section>
  );
}

/** 접는 칸: 칸 머리가 여닫는 버튼(기본 접힘). 접혀 있으면 머리만 — 머리 아래 선도 없다. */
export function ReportFold({ title, defaultOpen = false, children }: { title: string; defaultOpen?: boolean; children: ReactNode }) {
  const [open, setOpen] = useState(defaultOpen);
  return (
    <section aria-label={title} data-open={open ? "" : undefined} className={reportCardClass}>
      <h3 className={cn("flex min-w-0", open && "border-b border-line")}>
        <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)}
          className={cn("flex min-h-touch w-full min-w-0 items-center gap-2 px-3 py-2 text-left text-sm font-semibold text-fg hover:bg-canvas-hover", focusRing)}>
          <ChevronRight aria-hidden="true" className={cn("size-4 shrink-0 transition-transform", open && "rotate-90")} />
          <span className="min-w-0">{title}</span>
        </button>
      </h3>
      {open ? <div className="flex min-w-0 flex-col gap-2 p-3">{children}</div> : null}
    </section>
  );
}
