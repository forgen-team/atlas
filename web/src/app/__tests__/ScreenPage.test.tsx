import { render, screen, within } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import type { PageAction } from "@/src/shared/lib/screen-chrome";
import { openPageMenu } from "@/src/test/menu";
import { UIProviders } from "../UIProviders";
import { ScreenPage } from "../ScreenPage";

const SETTINGS: PageAction = { id: "settings", label: "지식 설정", icon: "settings", href: "/settings", kind: "settings" };
const SAVE: PageAction = { id: "save", label: "카드로 저장", icon: "plus" };
const EXPORT: PageAction = { id: "export", label: "대화 내보내기", icon: "download" };
const COPY: PageAction = { id: "copy", label: "대화 복사", icon: "copy" };
const MORE: PageAction = { id: "more", label: "다른 동작", kind: "more", icon: "copy" };
const DELETE: PageAction = { id: "delete", label: "대화 삭제", danger: true };

/** 폭 1024 이상(데스크톱)인지 — @forgen-team/ui PageActions 가 useIsSplit 로 배치를 고른다. */
function setWide(wide: boolean) {
  vi.stubGlobal("matchMedia", (query: string) => ({
    matches: wide && query.includes("min-width: 1024px"), media: query, onchange: null,
    addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
  }));
}
afterEach(() => { vi.unstubAllGlobals(); });

function renderHead(actions: PageAction[]) {
  return render(<MemoryRouter><UIProviders><ScreenPage title="대화" width="default" actions={actions}><p>본문</p></ScreenPage></UIProviders></MemoryRouter>);
}

/** 머리줄 동작 영역에서 밖에 그린 컨트롤 이름(순서대로) — ⋯ 는 "페이지 동작 더 보기". */
function outside(): string[] {
  const heading = screen.getByRole("heading", { level: 1, name: "대화" });
  const row = heading.closest("header")!;
  return [...row.querySelectorAll<HTMLElement>("a, button")].map((el) => el.getAttribute("aria-label") ?? el.textContent ?? "");
}

/** 펼친 ⋯ 메뉴 항목 이름 — 묶음마다 한 배열. 위험 동작은 마지막 묶음(구분선 뒤). */
async function menuGroups(): Promise<string[][]> {
  const menu = await openPageMenu(0);
  return within(menu).getAllByRole("group").map((g) => within(g).getAllByRole("menuitem").map((m) => m.textContent ?? ""));
}

describe("ScreenPage 머리 동작 (데스크톱 ≥1024)", () => {
  it("글자 버튼 최대 2 · '설정' · ⋯ — 나머지와 more 는 ⋯ 안", async () => {
    setWide(true);
    renderHead([SAVE, EXPORT, COPY, MORE, SETTINGS]);
    expect(outside()).toEqual(["카드로 저장", "대화 내보내기", "지식 설정", "페이지 동작 더 보기"]);
    expect(screen.getByRole("link", { name: "지식 설정" })).toHaveTextContent("설정");
    expect(await menuGroups()).toEqual([["대화 복사", "다른 동작"]]);
  });

  it("위험 동작은 앞 두 자리여도 버튼이 아니라 ⋯ 맨 아래 구분선 뒤", async () => {
    setWide(true);
    renderHead([DELETE, EXPORT, MORE, SETTINGS]);
    expect(screen.queryByRole("button", { name: "대화 삭제" })).toBeNull();
    expect(await menuGroups()).toEqual([["다른 동작"], ["대화 삭제"]]);
  });
});

describe("ScreenPage 머리 동작 (폰)", () => {
  it("아이콘 1 + ⋯(나머지 → '지식 설정' → 위험)", async () => {
    setWide(false);
    renderHead([SAVE, DELETE, EXPORT, MORE, SETTINGS]);
    expect(outside()).toEqual(["카드로 저장", "페이지 동작 더 보기"]);
    expect(screen.getByRole("button", { name: "카드로 저장" })).not.toHaveTextContent("카드로 저장");
    expect(await menuGroups()).toEqual([["대화 내보내기", "다른 동작", "지식 설정"], ["대화 삭제"]]);
  });

  it("kind more 는 아이콘이 있어도 밖에 꺼내지 않는다", async () => {
    setWide(false);
    renderHead([MORE, DELETE]);
    expect(outside()).toEqual(["페이지 동작 더 보기"]);
    expect(await menuGroups()).toEqual([["다른 동작"], ["대화 삭제"]]);
  });
});

describe("ScreenPage 틀 (정책 20 §7 · 점검 A1·A10)", () => {
  function renderPage(props: Partial<Parameters<typeof ScreenPage>[0]>, inShell = false) {
    setWide(true);
    return render(
      <MemoryRouter>
        <UIProviders inShell={inShell}>
          <ScreenPage title="수집" width="narrow" {...props}><p>본문</p></ScreenPage>
        </UIProviders>
      </MemoryRouter>,
    );
  }
  const frame = () => screen.getByText("본문").closest(".fg-page")!;

  it("단독판: 패키지 Page 폭 클래스 + 시작선(왼쪽) 정렬(in-shell 아님), 제목 h1 은 하나", () => {
    renderPage({ width: "wide" });
    expect(frame()).toHaveClass("fg-page", "fg-page--wide", "atlas-page");
    expect(frame()).not.toHaveClass("fg-page--in-shell");
    expect(screen.getAllByRole("heading", { level: 1 })).toHaveLength(1);
  });

  it("목록+상세(split)는 Page 가 상한 없이 앱 자리를 채운다(정책 20 §7 C-8 개정 4)", () => {
    renderPage({ width: "split" });
    expect(frame()).toHaveClass("fg-page--split");
    expect(frame()).not.toHaveClass("fg-shell-frame");
  });

  it("단독판 ← 는 Page back 으로, 배지는 제목과 같은 머리 줄", () => {
    renderPage({ back: { href: "/settings", label: "atlas 설정" }, badge: <span>SHOP</span> });
    expect(screen.getByRole("link", { name: "atlas 설정" })).toHaveAttribute("href", "/settings");
    expect(screen.getByText("SHOP").closest("header")).toBe(screen.getByRole("heading", { level: 1 }).closest("header"));
  });

  it("셸 안: 같은 폭 상한, 머리·h1·← 없음(셸이 그린다)", () => {
    renderPage({ back: { href: "/settings", label: "atlas 설정" } }, true);
    expect(frame()).toHaveClass("fg-page--narrow", "fg-page--in-shell");
    expect(screen.queryByRole("heading", { level: 1 })).toBeNull();
    expect(screen.queryByRole("link", { name: "atlas 설정" })).toBeNull();
  });
});
