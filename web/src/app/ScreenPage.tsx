import type { ReactNode } from "react";
import { Page, PageActions, type AppAction } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import type { PageAction, ScreenWidth } from "@/src/shared/lib/screen-chrome";
import { iconFor } from "@/src/shared/ui/icons";
import type { BackLink } from "./sections";

/** 셸 계약 모양(아이콘 이름)을 패키지 AppAction(아이콘 그림)으로. 이름이 없는 동작은 아이콘도 없다 — 폰에서 밖에 꺼내지 않는다. */
export function toAppAction(action: PageAction): AppAction {
  if (!action.icon) { return { ...action, icon: undefined }; }
  const Icon = iconFor(action.icon);
  return { ...action, icon: <Icon aria-hidden="true" /> };
}


interface ScreenPageProps {
  title: string;
  width: ScreenWidth;
  /** 단독판 ← (셸 안에서는 Page 가 그리지 않는다 — 셸 ←, D8) */
  back?: BackLink | null;
  /** 제목 옆 상태 배지(작업 공간 ▾·대상 종류). 단독판만 — 셸 안에서는 WitemsShell 이 본문 첫 줄에 그린다 */
  badge?: ReactNode;
  /** 페이지 동작(단독판). 셸 안에서는 ctx.setActions 로 넘긴다 */
  actions?: PageAction[];
  children: ReactNode;
}

/**
 * 모든 화면의 바깥 틀 = @forgen-team/ui Page(정책 20 §7 폭 · 단독판도 셸 안도 한 틀 — 화면 종류가 바뀌어도 시작선이 같다).
 * 단독판은 Page 가 머리(← · 제목 h1 · 페이지 동작)를 그리고, 셸 안(inShell)은 본문만 그린다 — 제목은 한 번만.
 * Page 머리에는 배지 자리가 없어 동작 칸 맨 앞에 두고 `.atlas-page`(globals.css)로 제목 바로 옆에 붙인다.
 * 페이지 동작 배치는 PageActions(셸과 같은 규칙 — 데스크톱 글자 버튼 2 · '설정' · ⋯, 폰 아이콘 1 · ⋯, kind "more" 는 늘 ⋯, 위험은 ⋯ 맨 아래).
 */
export function ScreenPage({ title, width, back, badge, actions = [], children }: ScreenPageProps) {
  const t = useT();
  const head = badge || actions.length > 0 ? (
    <div className="flex min-w-0 flex-1 items-center gap-2">
      {badge}
      <div className="ml-auto flex items-center">
        <PageActions actions={actions.map((a) => toAppAction(a))} moreLabel={t("app.page.more_actions")} />
      </div>
    </div>
  ) : undefined;
  return (
    <Page title={title} width={width} back={back ?? undefined} actions={head} className="atlas-page">
      {children}
    </Page>
  );
}
