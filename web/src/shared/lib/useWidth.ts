import { useLayoutEffect, useState } from "react";

/**
 * 요소의 실제 폭(테두리 상자, px). 칸 수·가로/세로 같은 배치는 창 폭(sm:·md:·lg:·xl:)이 아니라 이 폭으로 고른다 —
 * Witems 셸 안은 창이 넓어도 본문 칸이 좁다(왼쪽 메뉴만큼). 콜백 ref 라 그리는 요소가 바뀌어도 따라간다.
 * 재기 전·잴 수 없는 곳(jsdom)은 0 — 0 을 넓은 쪽으로 볼지는 쓰는 곳이 정한다.
 */
export function useWidth<T extends HTMLElement = HTMLElement>(): [(el: T | null) => void, number] {
  const [el, setEl] = useState<T | null>(null);
  const [width, setWidth] = useState(0);
  useLayoutEffect(() => {
    if (!el) { return undefined; }
    const measure = () => setWidth(el.getBoundingClientRect().width);
    measure();
    const ro = typeof ResizeObserver === "undefined" ? null : new ResizeObserver(measure);
    ro?.observe(el);
    return () => ro?.disconnect();
  }, [el]);
  return [setEl, width];
}

/** 폭 width 에 칸 하나가 min 이상 되도록 둘 수 있는 칸 수(1~max, 칸 사이 gap). 재기 전(0)은 1칸. */
export function fitCols(width: number, min: number, gap: number, max: number): number {
  return Math.max(1, Math.min(max, Math.floor((width + gap) / (min + gap))));
}
