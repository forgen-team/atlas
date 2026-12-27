import { useEffect, useLayoutEffect, useRef, useSyncExternalStore } from "react";
import { useLocation } from "react-router-dom";
import type { PageWidth } from "@forgen-team/ui";
import type { ShellAction } from "@/src/shared/config/runtime";

/**
 * 화면이 셸에 넘기는 머리 정보 — 구체적인 제목(강의 제목 등)과 페이지 동작(이동·설정). 셸(WitemsShell·AppShell)이
 * 읽어 Witems 는 ctx.setTitle·ctx.setActions 로, 단독판은 document.title 로 보낸다.
 * 자식 화면의 effect 가 부모 셸보다 먼저 돌아 셸이 덮어쓰지 않게 값을 여기 모은다.
 */
export interface PageAction extends Omit<ShellAction, "kind"> {
  kind?: ShellAction["kind"];
}

/**
 * 화면 본문 폭(정책 20 §7): @forgen-team/ui Page width(narrow 672 · default 768 · wide 896 · split 상한 없음(앱 자리 전체) · full · reading).
 * 셸 계약 ctx.setPageWidth 와 같은 이름이다. 화면 종류(read·split·canvas) → 폭은 app/screen-width.ts.
 */
export type ScreenWidth = PageWidth;

interface Chrome {
  title: string | null;
  /** title 을 넣은 화면의 경로 — 다른 경로의 셸 제목으로 쓰지 않는다(떠나는 화면 제목이 다음 화면에 붙어 셸에 가던 문제) */
  titlePath: string | null;
  /** 제목 옆 상태 배지 글자(대상 종류 "컴포넌트", "작업 공간" 등) — 정책 20 §6 머리 순서 */
  badge: string | null;
  actions: PageAction[] | null;
  /** 화면이 정한 본문 폭(null = 아직 안 정함 → default) */
  width: ScreenWidth | null;
  /** 화면 코드를 불러오는 중(Suspense 대기)인 경계 수 — 0 이 아니면 셸에 제목을 보내지 않는다(경로 기본 제목 → 화면 제목 두 번 가던 문제) */
  loading: number;
}

let chrome: Chrome = { title: null, titlePath: null, badge: null, actions: null, width: null, loading: 0 };
const listeners = new Set<() => void>();

function set(next: Partial<Chrome>) {
  chrome = { ...chrome, ...next };
  for (const listener of listeners) { listener(); }
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export function useScreenChrome(): Chrome {
  return useSyncExternalStore(subscribe, () => chrome, () => chrome);
}

/** 이 화면의 구체적인 제목(null·빈 값 = 셸의 경로별 기본 제목). 화면이 내려가면 지운다. */
export function useScreenTitle(title: string | null | undefined) {
  const value = title?.trim() ? title.trim() : null;
  const { pathname } = useLocation();
  useLayoutEffect(() => {
    set({ title: value, titlePath: pathname });
  }, [value, pathname]);
  useLayoutEffect(() => () => set({ title: null, titlePath: null }), []);
}

/** 이 경로에서 화면이 넣은 제목(없거나 다른 경로의 것이면 null). 렌더 값이 아니라 지금 값을 읽는다 — effect 안에서 부른다. */
export function screenTitleNow(pathname: string): string | null {
  return chrome.titlePath === pathname ? chrome.title : null;
}

/** 렌더용: 이 경로의 화면 제목(다른 경로에서 남은 값은 버린다). */
export function screenTitleOf(c: Chrome, pathname: string): string | null {
  return c.titlePath === pathname ? c.title : null;
}

/** Suspense fallback 이 부른다 — 화면 코드를 받는 동안은 셸 제목을 보류한다. */
export function useScreenLoading() {
  useLayoutEffect(() => {
    set({ loading: chrome.loading + 1 });
    return () => set({ loading: chrome.loading - 1 });
  }, []);
}

/** 제목 옆 상태 배지(대상 종류 등). 화면이 내려가면 지운다. Witems 에서는 셸 제목 옆에 자리가 없어 본문 첫 줄에 그린다. */
export function useScreenBadge(badge: string | null | undefined) {
  const value = badge?.trim() ? badge.trim() : null;
  useLayoutEffect(() => {
    set({ badge: value });
  }, [value]);
  useLayoutEffect(() => () => set({ badge: null }), []);
}

/**
 * 이 화면의 본문 폭 선언. 실제 폭은 셸(AppShell·WitemsShell)이 경로별 화면 종류 규칙(app/screen-width.ts)으로 정하고
 * @forgen-team/ui Page 로 그린다 — 선언은 오늘(첫 사용 중 default)에서만 읽는다. 화면은 `max-w-*` 를 직접 쓰지 않는다(정책 00).
 * 화면이 내려가면 지운다.
 */
export function useScreenWidth(width: ScreenWidth) {
  useLayoutEffect(() => {
    set({ width });
  }, [width]);
  useLayoutEffect(() => () => set({ width: null }), []);
}

/** 동작 목록을 바꿀 필요가 있는지 비교하는 열쇠(onSelect 는 매 렌더 새 함수라 뺀다). */
function actionsKey(actions: PageAction[] | null): string {
  return actions ? JSON.stringify(actions.map(({ onSelect, ...rest }) => ({ ...rest, run: Boolean(onSelect) }))) : "";
}

/**
 * 이 화면의 페이지 동작(화면 전체에 대한 이동·설정). 셸이 그린다 — Witems 상단 바 ⋯·제목 줄 버튼.
 * onSelect 는 마지막 렌더의 것을 부른다(목록이 같으면 셸에 다시 보내지 않는다).
 */
export function usePageActions(actions: PageAction[] | null) {
  const latest = useRef(actions);
  latest.current = actions;
  const mine = useRef<PageAction[] | null>(null);
  const key = actionsKey(actions);
  useLayoutEffect(() => {
    const current = latest.current;
    mine.current = current
      ? current.map((a) => (a.onSelect ? { ...a, onSelect: () => latest.current?.find((x) => x.id === a.id)?.onSelect?.() } : a))
      : null;
    set({ actions: mine.current });
  }, [key]);
  // 떠나는 화면의 정리는 다음 화면이 동작을 넣은 뒤에 돈다 — 내가 넣은 목록일 때만 지운다(atlas 수정).
  useEffect(() => () => {
    if (chrome.actions === mine.current) { set({ actions: null }); }
  }, []);
}

export function actionsSignature(actions: PageAction[] | null): string {
  return actionsKey(actions);
}
