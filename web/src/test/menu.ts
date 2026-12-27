import { fireEvent, screen, waitFor } from "@testing-library/react";
import { expect } from "vitest";

/**
 * ⋯ 메뉴를 열고 그 메뉴(role="menu") 요소를 돌려준다.
 * @forgen-team/ui(SEED) Menu 는 닫힌 메뉴도 DOM 에 둔다(`data-hidden`, CSS 로 숨김) — jsdom 은 CSS 가 없어
 * 데스크톱·폰 두 벌의 항목이 다 보이므로, 연 트리거의 `aria-controls` 로 그 메뉴만 집는다.
 */
export async function openMenu(trigger: HTMLElement): Promise<HTMLElement> {
  fireEvent.click(trigger);
  return waitFor(() => {
    expect(trigger).toHaveAttribute("aria-expanded", "true");
    const id = trigger.getAttribute("aria-controls");
    const menu = id ? document.getElementById(id) : null;
    if (!menu) { throw new Error("열린 메뉴를 찾지 못함"); }
    return menu;
  });
}

/** 페이지 머리의 n번째 "페이지 동작 더 보기"(0 = 데스크톱, 1 = 폰)를 연다. */
export function openPageMenu(index: number): Promise<HTMLElement> {
  return openMenu(screen.getAllByRole("button", { name: "페이지 동작 더 보기" })[index]!);
}
