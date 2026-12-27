import { AppFrame, Badge, ListSkeleton } from "@forgen-team/ui";
import { Suspense, useEffect } from "react";
import { Outlet, useLocation } from "react-router-dom";
import { RouteErrorBoundary } from "@/src/shared/ui/RouteErrorBoundary";
import { useScreenChrome } from "@/src/shared/lib/screen-chrome";
import { useAppCommands, useSectionBadges, useSectionNav, withSettings } from "./chrome";
import { AppPalette } from "./palette";
import { ScreenPage } from "./ScreenPage";
import { screenWidthFor } from "./screen-width";
import { backFor, isSectionRoot, tabTitle, titleFor } from "./sections";
import { WorkspaceBadge } from "./WorkspaceBadge";

/**
 * 단독판 셸: @forgen-team/ui AppFrame nav="top"(상단 바 atlas · ⌘K → 가로 섹션 탭 → 본문, 키트 ADR 0027 — 기능 페이지가 자기 왼쪽 업무 묶음 칸을 쓰므로 옆 메뉴·서랍 대신 모든 폭 탭) + 화면 틀 Page(← · 제목 · 상태 배지 · 페이지 동작 → 본문).
 * AppFrame 은 화면 머리를 그리지 않으므로 머리는 Page 가 그린다. 작업 공간 배지는 섹션 처음 화면의 제목 옆(재설계 결정 3).
 * 폭: 경로별 화면 종류 규칙(screen-width.ts — 목록+상세 split 앱 자리 전체 · 나머지 read 768). 틀은 창 전체(바깥 여백 16/24/32 안쪽)이고
 * 상단 바·탭 줄은 모든 화면에서 전체 폭, 본문 Page 는 시작선(왼쪽)에 붙어 자기 종류 폭만큼 넓어진다(정책 20 §7 C-8 개정 4) —
 * 그래서 AppFrame width 는 주지 않는다(키트 beta.49 부터 틀 폭을 바꾸지 않는 호환용). 설정·운영은 섹션이 아니라 탭은 그대로 두고 현재 표시만 없다(정책 20 §4).
 */
export function AppShell() {
  const { pathname, search } = useLocation();
  const chrome = useScreenChrome();
  const title = chrome.title ?? titleFor(pathname);
  const width = screenWidthFor(pathname, chrome.width);
  const { sections, current } = useSectionNav(useSectionBadges());
  const commands = useAppCommands(true);
  useEffect(() => {
    document.title = tabTitle(title);
  }, [title]);
  const badge = chrome.badge ? <Badge>{chrome.badge}</Badge> : isSectionRoot(pathname) ? <WorkspaceBadge /> : null;

  return (
    // ⌘K 는 AppFrame commands 대신 앱 팔레트(AppPalette — 같은 버튼 모양 + 카드·업무 영역 검색, QA-12)
    <AppFrame nav="top" brand={{ name: "atlas", href: "/" }} sections={sections} current={current}
      actions={<AppPalette commands={commands} />}>
      <ScreenPage title={title} width={width} back={backFor(pathname, search)} badge={badge} actions={withSettings(chrome.actions, pathname)}>
        <div className="flex min-w-0 flex-1 flex-col">
          <Suspense fallback={<ListSkeleton rows={6} />}>
            <RouteErrorBoundary resetKey={pathname}>
              <Outlet />
            </RouteErrorBoundary>
          </Suspense>
        </div>
      </ScreenPage>
    </AppFrame>
  );
}
