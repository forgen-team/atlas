import { AppFrame, Badge, ListSkeleton } from "@wooo-jin/ui";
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
 * 단독판 셸: @wooo-jin/ui AppFrame(상단 바 atlas · ⌘K → 섹션 메뉴 4 → 본문) + 화면 틀 Page(← · 제목 · 상태 배지 · 페이지 동작 → 본문).
 * AppFrame 은 화면 머리를 그리지 않으므로 머리는 Page 가 그린다. 작업 공간 배지는 섹션 처음 화면의 제목 옆(재설계 결정 3).
 * 폭: 경로별 화면 종류 규칙(screen-width.ts — 목록+상세·오늘 split 1440 · 그림 canvas · 나머지 read 768). 머리와 본문이 같은 폭에서 가운데 정렬(정책 20 §7) —
 * split 이면 AppFrame width today(1440), 그 밖은 default(1600). 설정·운영은 섹션이 아니라 탭은 그대로 두고 현재 표시만 없다(정책 20 §4).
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
    <AppFrame brand={{ name: "atlas", href: "/" }} sections={sections} current={current}
      actions={<AppPalette commands={commands} />} width={width === "full" ? "default" : "today"}>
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
