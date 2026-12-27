import { useCallback, useEffect, useState, type RefCallback } from "react";
import type { ColorMode } from "@xyflow/react";

const toMode = (theme: string | null | undefined): ColorMode => (theme === "dark" || theme === "light" ? theme : "system");

/**
 * 앱 테마(data-theme)를 @xyflow 의 colorMode 로 — 단독판은 <html>, Witems 는 셸이 마운트 요소에 단다.
 * 그래프를 감싼 요소에 ref 를 달면 가장 가까운 [data-theme] 을 지켜보다가 테마를 바꾸면 따라 바뀐다.
 * data-theme 이 없으면 "system"(@forgen-team/tokens 의 prefers-color-scheme 대체와 같은 규칙).
 */
export function useFlowColorMode(): [RefCallback<HTMLElement>, ColorMode] {
  const [el, setEl] = useState<HTMLElement | null>(null);
  const [mode, setMode] = useState<ColorMode>("system");
  const ref = useCallback<RefCallback<HTMLElement>>((node) => setEl(node), []);
  useEffect(() => {
    if (!el) { return undefined; }
    const read = () => setMode(toMode(el.closest("[data-theme]")?.getAttribute("data-theme")));
    read();
    const target = el.closest("[data-theme]") ?? document.documentElement;
    const observer = new MutationObserver(read);
    observer.observe(target, { attributes: true, attributeFilter: ["data-theme"] });
    return () => observer.disconnect();
  }, [el]);
  return [ref, mode];
}
