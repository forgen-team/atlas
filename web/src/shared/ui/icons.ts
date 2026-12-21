import { Copy, Download, Link2, MoreHorizontal, Plus, RefreshCw, Search, Settings, UploadCloud, type LucideIcon } from "lucide-react";

/** 페이지 동작 icon 이름(lucide kebab-case — Witems 셸이 같은 이름으로 그린다) → 단독판에서 쓸 아이콘. */
const ICONS: Record<string, LucideIcon> = {
  search: Search,
  link: Link2,
  "refresh-cw": RefreshCw,
  plus: Plus,
  settings: Settings,
  download: Download,
  copy: Copy,
  "upload-cloud": UploadCloud,
};

/** 아이콘 그림이 있는 이름인가(없는 이름은 ⋯ 로 그려져 '더 보기' 버튼이 둘로 보였다 — 2026-12-09 조정자 실측). */
export function hasIcon(name: string): boolean {
  return name in ICONS;
}

export function iconFor(name: string | undefined): LucideIcon {
  return (name && ICONS[name]) || MoreHorizontal;
}
