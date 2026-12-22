import { Fragment } from "react";
import { cn } from "@/src/shared/lib/cn";

/** 경로·코드 이름을 자르지 않고 꺾는다: / 와 . 뒤에만 꺾을 자리(<wbr>)를 둬 글자 중간이 아니라 구분자에서 줄이 바뀐다. */
export function CodePath({ text, className }: { text: string; className?: string }) {
  const parts = text.split(/(?<=[/.])/);
  return (
    <code className={cn("block min-w-0 break-words font-mono text-xs text-fg-muted", className)}>
      {/* 조각 안(하이픈 등)에서는 꺾지 않는다 — 칸보다 긴 조각만 글자에서 꺾인다(가로 넘침 방지) */}
      {parts.map((p, i) => <Fragment key={i}>{p.length <= 32 ? <span className="whitespace-nowrap">{p}</span> : p}{i < parts.length - 1 ? <wbr /> : null}</Fragment>)}
    </code>
  );
}
