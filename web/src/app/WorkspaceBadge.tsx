import { Badge, Button, Menu, type MenuItemDef } from "@forgen-team/ui";
import { ChevronDown } from "lucide-react";
import { useT } from "@/src/shared/i18n";
import { chooseWorkspace, useCurrentWorkspace } from "@/src/shared/lib/workspace";

export const MANAGE_WORKSPACES_PATH = "/settings/collect";

/**
 * 작업 공간 배지(재설계 결정 3): 제목 옆 `ERP ▾` — 누르면 작업 공간 고르기, 목록 맨 아래 `작업 공간 관리`(설정 › 수집).
 * 작업 공간이 하나면 배지만(▾ 없음), 없으면 그리지 않는다(첫 사용은 오늘의 첫 사용 카드).
 */
export function WorkspaceBadge() {
  const t = useT();
  const { workspace, list, isLoading } = useCurrentWorkspace();
  if (isLoading || !workspace) { return null; }
  if (list.length === 1) { return <Badge>{workspace.name}</Badge>; }
  const items: MenuItemDef[] = [
    ...list.map((w) => ({ key: w.id, label: w.id === workspace.id ? t("app.workspace.current", { name: w.name }) : w.name, onSelect: () => chooseWorkspace(w.id) })),
    { key: "manage", label: t("app.workspace.manage"), href: MANAGE_WORKSPACES_PATH },
  ];
  return (
    <Menu
      label={t("app.workspace.switch", { name: workspace.name })}
      items={items}
      trigger={(
        <Button variant="outline" size="sm" aria-label={t("app.workspace.switch", { name: workspace.name })}>
          <span className="max-w-[12rem] truncate">{workspace.name}</span>
          <ChevronDown aria-hidden="true" className="size-3.5" />
        </Button>
      )}
    />
  );
}
