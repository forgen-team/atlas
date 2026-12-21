import type { ShellCommand } from "@/src/shared/config/runtime";
import { t, type MessageKey, type Params } from "@/src/shared/i18n";

/** ⌘K 전체 한도(셸 계약)와 그 안의 기능 몫. */
export const COMMAND_LIMIT = 50;
export const FEATURE_COMMAND_LIMIT = 42;

/** 기능 명령에 넣을 것(pages/features 의 Feature 중 필요한 것만). */
export interface FeatureCommand {
  id: string;
  /** 업무 이름(주문) */
  label: string;
  area?: string;
  words?: string[];
}

/** 기능 목록 API 의 한 기능에서 찾기 낱말을 모은다: 화면 낱말 · 경로 별칭 · 사전 말(회원가입, payment — 묻기와 같은 사전). */
export function featureCommandOf(f: { id: string; name: string; areaName?: string; words?: string[] | null; aliases?: string[] | null; terms?: string[] | null }): FeatureCommand {
  return { id: f.id, label: f.name, area: f.areaName, words: [...(f.words ?? []), ...(f.aliases ?? []), ...(f.terms ?? [])] };
}

/** 이름이 같은 기능은 업무 영역을 붙여 가르고, 그래도 같으면 하나만 둔다(명령에는 보조글 자리가 없다). */
export function distinctFeatures(features: FeatureCommand[]): FeatureCommand[] {
  const count = new Map<string, number>();
  for (const f of features) { count.set(f.label, (count.get(f.label) ?? 0) + 1); }
  const seen = new Set<string>();
  const out: FeatureCommand[] = [];
  for (const f of features) {
    const label = (count.get(f.label) ?? 0) > 1 && f.area ? `${f.label} · ${f.area}` : f.label;
    if (seen.has(label)) { continue; }
    seen.add(label);
    out.push({ ...f, label });
  }
  return out;
}

/** 사전의 쉼표 목록 → 찾기 낱말 */
const words = (tr: Translate, key: MessageKey) => tr(key).split(",").map((w) => w.trim()).filter(Boolean);

type Translate = (key: MessageKey, params?: Params) => string;

/**
 * ⌘K 명령(시안 v2: 기능 · 변경 영향 · 변경 기록 세 섹션 — 묻기는 기능 화면 안) — 단독판 AppFrame 팔레트와 Witems 셸 ctx.setCommands 가 같이 쓴다(app/chrome useAppCommands).
 * 이동은 href(앱 경로), '지금 모으기'는 onSelect — 작업 공간이 있고 쓸 수 있을 때만 넣는다.
 * 뒤에 지금 작업 공간의 기능(group `기능`, 기능 페이지로)을 붙인다. 전체 최대 50개.
 */
export function buildCommands(syncNow: (() => void) | undefined, features: FeatureCommand[] = [], tr: Translate = t): ShellCommand[] {
  const list: ShellCommand[] = [
    { id: "features", label: tr("witems.cmd.features"), keywords: words(tr, "witems.cmd.kw_features"), href: "/" },
    { id: "impact", label: tr("witems.cmd.impact"), keywords: words(tr, "witems.cmd.kw_impact"), href: "/impact" },
    { id: "changes", label: tr("witems.cmd.changes"), keywords: words(tr, "witems.cmd.kw_changes"), href: "/changes" },
    { id: "collect", label: tr("witems.cmd.collect"), keywords: words(tr, "witems.cmd.kw_collect"), href: "/settings/collect" },
    { id: "settings", label: tr("witems.cmd.settings"), keywords: words(tr, "witems.cmd.kw_settings"), href: "/settings" },
  ];
  // 평가(골든 세트) 화면은 사내판에만 있다 — 공개판은 같은 일을 CLI(`atlas eval`)로 한다.
  if (__WITEMS__) { list.push({ id: "eval", label: tr("witems.cmd.eval"), group: tr("witems.cmd.group_ops"), keywords: words(tr, "witems.cmd.kw_eval"), href: "/ops/eval" }); }
  if (syncNow) { list.push({ id: "sync", label: tr("witems.cmd.sync"), keywords: words(tr, "witems.cmd.kw_sync"), onSelect: syncNow }); }
  const room = Math.min(FEATURE_COMMAND_LIMIT, COMMAND_LIMIT - list.length);
  for (const f of distinctFeatures(features).slice(0, Math.max(0, room))) {
    list.push({
      id: `feature:${f.id}`, label: f.label, group: tr("witems.cmd.group_features"),
      keywords: [...words(tr, "witems.cmd.kw_feature"), ...(f.area ? [f.area] : []), ...(f.words ?? [])],
      href: `/features/${encodeURIComponent(f.id)}`,
    });
  }
  return list;
}
