import { useSyncExternalStore } from "react";

/** 화면 한 곳(NoticeHost)에 뜨는 짧은 알림(UI-PAGE-LAYOUT §5) — 페이지 동작처럼 화면 밖에서 끝난 일의 결과를 알린다. */
export interface Notice {
  id: number;
  text: string;
  tone: "info" | "error";
}

let current: Notice | null = null;
let seq = 0;
const listeners = new Set<() => void>();

function emit() {
  for (const listener of listeners) { listener(); }
}

export function notify(text: string, tone: Notice["tone"] = "info"): void {
  seq += 1;
  current = { id: seq, text, tone };
  emit();
}

export function dismissNotice(id: number): void {
  if (current?.id === id) {
    current = null;
    emit();
  }
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function useNotice(): Notice | null {
  return useSyncExternalStore(subscribe, () => current, () => current);
}
