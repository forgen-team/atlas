import { useEffect, useMemo, useRef } from "react";
import { t, useT } from "@/src/shared/i18n";
import { useLocation } from "react-router-dom";
import type { AppSection } from "@forgen-team/ui";
import { useFeatures } from "@/src/pages/features/api";
import { buildCommands, featureCommandOf, type FeatureCommand } from "@/src/app/commands";
import { useCollectNow } from "@/src/shared/api/atlas";
import type { ShellCommand } from "@/src/shared/config/runtime";
import type { PageAction } from "@/src/shared/lib/screen-chrome";
import { useReadOnly } from "@/src/shared/lib/read-only";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SECTIONS, sectionOf, type SectionId } from "./sections";

/** 앱 설정 진입(정책 20 §2 자리, 재설계 §2-7·결정 1: 'atlas 설정'). */
export const SETTINGS_ACTION: PageAction = { id: "settings", get label() { return t("app.title.settings"); }, icon: "settings", href: "/settings", kind: "settings" };

/** 셸에 넘길 최종 동작: 화면의 동작 + 마지막 'atlas 설정'(설정·운영 화면에서는 뺀다). */
export function withSettings(actions: PageAction[] | null, pathname: string): PageAction[] {
  const own = actions ?? [];
  return pathname.startsWith("/settings") || pathname.startsWith("/ops") ? own : [...own, SETTINGS_ACTION];
}

/** '지금 모으기'(POST collect/now) — 작업 공간이 없거나 읽기 전용이면 undefined. ⌘K 명령이 쓴다. */
export function useCollectNowAction(): (() => void) | undefined {
  const { workspace } = useCurrentWorkspace();
  const readOnly = useReadOnly();
  const collect = useCollectNow();
  return workspace && !readOnly ? () => collect.mutate([workspace.id]) : undefined;
}

/** 섹션 배지: 시안 v2 의 두 구역(기능·묻기)에는 달 수가 없다 — 규칙 확인은 기능 페이지 '주의할 규칙'에서 한다. */
export function useSectionBadges(): Partial<Record<SectionId, number>> {
  return useMemo(() => ({}), []);
}

/** 탭마다 마지막으로 본 주소 — 다른 탭에 갔다 돌아오면 거기로(UI-PAGE-LAYOUT §2). 지금 탭을 다시 누르면 그 탭의 처음 화면. */
const lastAddress = new Map<SectionId, string>();

/** 단독판 AppFrame 섹션 메뉴(Witems 에서는 셸이 manifest nav.items 로 그린다): 섹션 2(기능·묻기) + 배지, 지금 섹션(섹션 밖 화면은 undefined). */
export function useSectionNav(badges: Partial<Record<SectionId, number>>): { sections: AppSection[]; current: SectionId | undefined } {
  const { pathname, search } = useLocation();
  const current = sectionOf(pathname)?.id;
  useEffect(() => {
    if (current) { lastAddress.set(current, `${pathname}${search}`); }
  }, [current, pathname, search]);
  const sections = SECTIONS.map((section) => {
    const href = section.id === current ? section.path : (lastAddress.get(section.id) ?? section.path);
    const count = badges[section.id] ?? 0;
    return { value: section.id, label: section.label, href, count: count > 0 ? count : undefined };
  });
  return { sections, current };
}

/** ⌘K 에 넣을 지금 작업 공간의 기능(목록 순서 그대로). 못 읽으면 없음. */
function useFeatureCommands(enabled: boolean): FeatureCommand[] {
  const ws = useCurrentWorkspace().workspace?.id ?? null;
  const data = useFeatures(enabled ? ws : null).data?.features;
  return useMemo(() => (data ?? []).map((f) => featureCommandOf(f)), [data]);
}

/**
 * ⌘K 명령(시안 v2: 기능·묻기 + 기능 페이지) — 단독판 AppFrame 팔레트와 Witems 셸 ctx.setCommands 가 같은 목록을 쓴다.
 * enabled 가 거짓이면(⌘K 를 받지 않는 구버전 셸) 기능 목록을 읽지 않는다.
 */
export function useAppCommands(enabled: boolean): ShellCommand[] {
  const collectNow = useCollectNowAction();
  const latestSync = useRef(collectNow);
  latestSync.current = collectNow;
  const canSync = Boolean(collectNow);
  const features = useFeatureCommands(enabled);
  const tr = useT();
  return useMemo(() => buildCommands(canSync ? () => latestSync.current?.() : undefined, features, tr), [canSync, features, tr]);
}
