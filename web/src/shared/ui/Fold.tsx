import { useState, type ReactNode } from "react";
import { ChevronRight } from "lucide-react";
import { cn, focusRing } from "@/src/shared/lib/cn";

/**
 * 접는 구역: 제목 + 개수, 누르면 펼친다. 답 화면의 코드로 보면·못 본 것·검증에서 빠진 것·근거 묶음과 답 맨 위 본 코드 줄(CoverageBar)이 같은 모양.
 * label 은 구역 이름(없으면 제목), badge 는 개수 뒤의 짧은 상태 글자. 펼치면 data-open — 여러 칸 격자에서 펼친 구역이 한 줄을 다 쓴다([&>[data-open]]:col-span-full).
 */
export function Fold({ title, count, badge, label, defaultOpen = false, open: openProp, onOpenChange, tone, children }: {
  title: string;
  count?: number;
  badge?: string;
  label?: string;
  defaultOpen?: boolean;
  /** 밖에서 여닫을 때(근거 번호를 누르면 근거 묶음이 펼쳐진다) */
  open?: boolean;
  onOpenChange?: (open: boolean) => void;
  tone?: "warning";
  children: ReactNode;
}) {
  const [own, setOwn] = useState(defaultOpen);
  const open = openProp ?? own;
  const setOpen = (f: (v: boolean) => boolean) => {
    const next = f(open);
    setOwn(next);
    onOpenChange?.(next);
  };
  return (
    <section aria-label={label ?? title} data-open={open ? "" : undefined} className="flex min-w-0 flex-col border-t border-line-subtle">
      <h3>
        <button type="button" aria-expanded={open} onClick={() => setOpen((v) => !v)}
          className={cn("flex min-h-touch w-full items-center gap-2 text-left text-sm font-semibold hover:bg-canvas-hover", tone === "warning" ? "text-warning" : "text-fg-secondary", focusRing)}>
          <ChevronRight aria-hidden="true" className={cn("size-4 shrink-0 transition-transform", open ? "rotate-90" : "")} />
          {/* 한글은 낱말 단위로 꺾고(keep-all), 낱말 하나가 줄보다 길 때만 그 안에서 꺾는다. 뒤 badge 는 처음 폭 0(basis-0)에서 남는 폭만 채우고
              넘치면 말줄임 — 긴 목록을 badge 로 받아도 제목이 제 폭을 먼저 갖는다(한 글자 폭으로 눌리지 않게) */}
          <span className="min-w-0 break-keep [overflow-wrap:anywhere]">{title}</span>
          {count != null ? <span className="shrink-0 font-normal text-fg-muted">{count}</span> : null}
          {badge ? <span title={badge} className="min-w-0 flex-1 basis-0 truncate text-xs">{badge}</span> : null}
        </button>
      </h3>
      {open ? <div className="pb-3 pl-6">{children}</div> : null}
    </section>
  );
}

export interface FoldTab {
  id: string;
  title: string;
  /** 제목 뒤 개수(글로 줄 때는 "30곳"처럼 단위까지) */
  count?: number | string;
  tone?: "warning";
  content: ReactNode;
}

/**
 * 접는 구역 여럿을 한 줄 탭으로: 제목 + 개수만 한 줄에 놓고, 누른 하나만 그 아래에 펼친다(다시 누르면 접힘).
 * 답 화면 아래의 자세한 규칙·담당자에게 물어볼 것·읽지 않은 코드·근거 코드·뺀 문장 — 접힌 Fold 를 여러 줄 쌓지 않으려고.
 */
export function FoldTabs({ tabs, label }: { tabs: FoldTab[]; label: string }) {
  const [open, setOpen] = useState<string | null>(null);
  const shown = tabs.find((x) => x.id === open);
  if (tabs.length === 0) { return null; }
  return (
    // 리포트의 한 칸처럼 테두리·면(답 화면의 다른 칸과 같은 모양) — 탭 줄이 칸 머리
    <section aria-label={label} className="flex min-w-0 flex-col border border-line bg-canvas-elevated">
      <div className="flex flex-wrap">
        {tabs.map((x) => {
          const on = x.id === open;
          return (
            <button key={x.id} type="button" aria-expanded={on} onClick={() => setOpen(on ? null : x.id)}
              className={cn("flex min-h-touch items-center gap-1 border-t-2 px-3 text-sm hover:bg-canvas-hover", focusRing,
                on ? (x.tone === "warning" ? "border-warning" : "border-fg-secondary") : "border-transparent",
                x.tone === "warning" ? "text-warning" : on ? "text-fg" : "text-fg-secondary")}>
              <span>{x.title}</span>
              {x.count != null ? <span className={x.tone === "warning" ? "" : "text-fg-muted"}>{x.count}</span> : null}
            </button>
          );
        })}
      </div>
      {shown ? <section aria-label={shown.title} data-fold-pane={shown.id} className="border-t border-line bg-canvas-subtle p-3">{shown.content}</section> : null}
    </section>
  );
}
