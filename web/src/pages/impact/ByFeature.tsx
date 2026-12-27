import { useMemo, useState } from "react";
import { Button } from "@forgen-team/ui";
import type { ImpactGraph, ImpactNode, PolicyLink } from "@/src/pages/code/impact/api";
import { CandidateSplit } from "@/src/pages/code/impact/CandidateSplit";
import { groupDirect } from "@/src/pages/code/impact/ResultView";
import { featureHref, useFeatures } from "@/src/pages/features/api";
import { nodeName } from "@/src/pages/features/nodeNames";
import { fitCols, useWidth } from "@/src/shared/lib/useWidth";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { ReportCard } from "@/src/shared/ui/ReportCard";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { isConfirmed } from "@/src/shared/ui/KnowledgeBadges";
import { plainRuleTitle } from "@/src/shared/lib/knowledge-labels";
import { groupByFeature, type FeatureImpactGroup } from "./featureGroups";

/** 한 기능에서 이름으로 보이는 영향 곳 수 — 나머지는 '외 N' */
const SHOWN_PLACES = 4;

const LINK = cn("inline-flex min-h-touch items-center text-sm text-accent-text underline-offset-2 hover:underline", focusRing);

function RuleRows({ list, href }: { list: PolicyLink[]; href: string }) {
  return (
    <ul className="flex flex-col">
      {list.map((p) => (
        <li key={p.cardId} className="flex min-w-0 items-center gap-2">
          {/* 확인 전·확인됨은 위 묶음 제목이 한 번 말한다 — 줄마다 표를 다시 달지 않는다 */}
          <AppLink to={href} className={cn("inline-flex min-h-touch min-w-0 items-center break-words text-sm text-fg underline-offset-2 hover:underline", focusRing)}>{plainRuleTitle(p.title)}</AppLink>
        </li>
      ))}
    </ul>
  );
}

function FeatureCard({ g, nameOf, mark }: { g: FeatureImpactGroup; nameOf: (n: ImpactNode) => string | null; mark: string | null }) {
  const t = useT();
  const page = featureHref(g.feature.id);
  const places = groupDirect(g.impacted, nameOf);
  // 카드 제목(기능 이름)과 같은 이름은 목록에서 뺀다 — 제목이 이미 말한다
  const named = places.map((p) => p.name ?? p.file).filter((n) => n !== g.feature.name);
  const shown = named.slice(0, SHOWN_PLACES);
  const rest = named.length - shown.length;
  return (
    <li className="flex min-w-0 flex-col gap-2 border border-line bg-canvas-elevated p-3 md:p-4">
      <div className="flex min-w-0 flex-wrap items-center gap-x-2 gap-y-1">
        <AppLink to={page} className={cn("inline-flex min-h-touch min-w-0 items-center break-words text-base font-semibold text-fg underline-offset-2 hover:underline", focusRing)}>
          {g.feature.name}
        </AppLink>
        {mark ? <span className="shrink-0 border border-line-subtle px-1 text-xs text-fg-secondary">{mark}</span> : null}
        {g.feature.areaName ? <span className="shrink-0 text-xs text-fg-muted">{g.feature.areaName}</span> : null}
      </div>
      {g.impacted.length > 0 ? (
        <p className="min-w-0 break-words text-sm text-fg-secondary">
          <span className="font-medium text-fg">{t("impact.features.places", { count: g.impacted.length })}</span>
          {shown.length > 0 ? <>{" · "}{shown.join(", ")}{rest > 0 ? ` +${rest}` : ""}</> : null}
        </p>
      ) : null}
      {g.rules.length > 0 ? (
        <div className="flex min-w-0 flex-col gap-1">
          <h4 className="text-xs font-semibold text-fg-secondary">{t("impact.features.rules")}</h4>
          <CandidateSplit items={g.rules} confirmed={(p) => isConfirmed(p.status)} label={t("impact.features.rule_cards")} quiet
            render={(list) => <RuleRows list={list} href={`${page}#watch`} />} />
        </div>
      ) : null}
      <div className="flex min-w-0 flex-wrap items-center gap-x-3 text-xs text-fg-secondary">
        <span className="tabular-nums">{t("impact.features.tests", { count: g.tests.length })}</span>
        {g.untested > 0 ? <span className="tabular-nums text-warning">{t("impact.features.untested", { count: g.untested })}</span> : null}
        <AppLink to={`${page}#code`} className={LINK}>{t("impact.features.code")}</AppLink>
      </div>
    </li>
  );
}

/**
 * 기능 한 줄(질문 화면, 2026-12-11 오너가 고른 양식): 기능 이름(기능 페이지) · 영향 코드 n곳 · 확인 전 규칙 n(#watch) · 테스트 n · 코드 위치(#code).
 * 칸 폭을 고정하지 않고 줄 안에서 넘치면 다음 줄로(셸 안 좁은 본문·휴대폰에서도 가로로 넘치지 않게).
 */
/** 칸 바깥 폭이 이만큼 되면 기능 줄을 칸 배치(이름 | 영향 코드 | 확인 전 규칙 | 확인된 규칙 | 테스트 | 코드 위치, 빈 항목도 자리)로. */
export const FEATURE_COLS_MIN = 640;
/** 기능 카드 한 장의 최소 폭 — 카드 목록 칸 수는 창 폭이 아니라 목록의 실제 폭으로(2칸·넓은 화면 3칸까지) */
const CARD_MIN = 400;
const CARD_GRID: Record<number, string> = { 1: "grid-cols-1", 2: "grid-cols-2", 3: "grid-cols-3" };

function FeatureRow({ g, cols, mark }: { g: FeatureImpactGroup; cols: boolean; mark: string | null }) {
  const t = useT();
  const page = featureHref(g.feature.id);
  const open = g.rules.filter((p) => !isConfirmed(p.status)).length;
  const done = g.rules.length - open;
  const meta = "whitespace-nowrap tabular-nums";
  return (
    // 넓은 폭: 목록 전체가 한 격자(subgrid)라 「영향받는 코드 n곳」 등 항목이 줄마다 같은 x 에서 시작하고, 없는 항목도 빈 칸으로 자리를 지킨다.
    // 좁은 폭: 이름 아래로 흘려 쓴다(빈 항목은 자리 없음)
    // 줄 첫 글자 위치는 영향받는 곳 목록 줄과 같게(투명 왼쪽 테두리 2px + 안쪽 여백 0.25rem).
    // 목록 구분선 색(divide-*)이 li 테두리 색 전체를 덮으므로 왼쪽 테두리 색만 투명으로 못 박는다
    <li className={cn("min-w-0 items-baseline border-l-2 !border-l-transparent px-1 py-1", cols ? "col-span-full grid grid-cols-subgrid" : "flex flex-wrap gap-x-4")}>
      <span className={cn("flex min-w-0 flex-wrap items-baseline gap-x-2", !cols && "flex-1 basis-48")}>
        <AppLink to={page} className={cn("inline-flex min-h-touch min-w-0 items-center break-words text-sm font-semibold text-fg underline-offset-2 hover:underline", focusRing)}>
          {g.feature.name}
        </AppLink>
        {mark ? <span className="shrink-0 border border-line-subtle px-1 text-xs text-fg-secondary">{mark}</span> : null}
      </span>
      <span className={cn("min-w-0 text-xs text-fg-secondary", cols ? "contents" : "flex flex-wrap items-baseline gap-x-4")}>
        <span className={meta}>{t("impact.features.places", { count: g.impacted.length })}</span>
        {open > 0 ? <AppLink to={`${page}#watch`} className={cn(meta, "inline-flex min-h-touch items-center text-fg underline-offset-2 hover:underline", focusRing)}>{t("impact.features.rules_open", { count: open })}</AppLink> : cols ? <span /> : null}
        {done > 0 ? <AppLink to={`${page}#watch`} className={cn(meta, "inline-flex min-h-touch items-center underline-offset-2 hover:underline", focusRing)}>{t("impact.features.rules_done", { count: done })}</AppLink> : cols ? <span /> : null}
        <span className={meta}>{t("impact.features.tests", { count: g.tests.length })}</span>
        <AppLink to={`${page}#code`} className={cn(LINK, "text-xs")}>{t("impact.features.code")}</AppLink>
      </span>
    </li>
  );
}

/**
 * 결과를 기능별로(변경 영향 결과 첫 구역): 이 변경이 닿는 기능 — 기능마다 기능 페이지 링크, 영향 곳(업무 이름), 주의할 규칙(#watch),
 * 테스트, 코드 위치(#code). 코드 이름은 아래 '전체 결과'를 펼친 곳에만 둔다.
 * wide 면(변경 영향 질문 화면) 넓은 화면(xl)에서 카드 셋을 한 줄에. 카드 높이는 저마다(items-start).
 */
/**
 * changedLabel: 바꾼 곳이 든 기능에 붙는 표 — 기본은 질문이 가리킨 곳(질문 화면), 변경 기록은 "이번에 바뀐 곳".
 * changedIds: 주면 표를 그래프의 바꾼 곳 대신 이 기능들에만 붙인다(변경 기록: 위 「바뀐 기능」 목록과 같은 기준).
 * title: 구역 제목(기본 impact.features.title).
 */
export function ByFeature({ ws, graph, limit, wide, rows, changedLabel, changedIds, title: heading }: { ws: string; graph: ImpactGraph; limit?: number; wide?: boolean; rows?: boolean; changedLabel?: string; changedIds?: ReadonlySet<string>; title?: string }) {
  const t = useT();
  const label = changedLabel ?? t("impact.features.changed");
  const markOf = (g: FeatureImpactGroup) => ((changedIds ? changedIds.has(g.feature.id) : g.changed.length > 0) ? label : null);
  const [all, setAll] = useState(false);
  const [measure, width] = useWidth();
  const features = useFeatures(ws).data?.features;
  const by = useMemo(() => {
    const grouped = groupByFeature(graph, features ?? []);
    // changedIds 가 있으면(변경 기록) 직접 바뀐 기능은 위 목록이 이미 말하니 뒤로 — 번진 기능이 먼저 (안정 정렬이라 그 안의 순서는 그대로)
    if (!changedIds) { return grouped; }
    const changed = (g: FeatureImpactGroup) => Number(changedIds.has(g.feature.id));
    return { ...grouped, groups: [...grouped.groups].sort((a, b) => changed(a) - changed(b)) };
  }, [graph, features, changedIds]);
  const nameOf = useMemo(() => {
    const api = (label: string) => t("features.impact.api", { api: label });
    return (n: ImpactNode) => nodeName(features ?? [], n, api);
  }, [features, t]);
  if (!features) { return null; }
  const title = heading ?? t("impact.features.title");
  const more = limit && by.groups.length > limit ? (
    <div>
      <Button type="button" size="sm" variant="ghost" aria-expanded={all} onClick={() => setAll((v) => !v)}>
        {all ? t("impact.features.less") : t("impact.features.more", { count: by.groups.length - limit })}
      </Button>
    </div>
  ) : null;
  if (rows) {
    // 질문 화면: 리포트 칸 하나에 기능마다 한 줄(큰 카드 대신) — 영향받는 곳은 위 칸이 이미 곳마다 보인다
    const cols = width >= FEATURE_COLS_MIN;
    return (
      <div ref={measure} data-cols={cols ? "" : undefined} className="min-w-0">
      <ReportCard title={title} count={by.groups.length}>
        {by.groups.length === 0 ? <p className="text-sm text-fg-muted">{t("impact.features.none")}</p> : (
          <ul aria-label={title} className={cn("min-w-0 divide-y divide-line-subtle", cols ? "grid grid-cols-[minmax(0,1fr)_repeat(5,max-content)] gap-x-4" : "flex flex-col")}>
            {(all || !limit ? by.groups : by.groups.slice(0, limit)).map((g) => <FeatureRow key={g.feature.id} g={g} cols={cols} mark={markOf(g)} />)}
          </ul>
        )}
        {/* 「기능 n개 더 보기」 글자를 기능 이름 왼쪽 끝에 — 공용 Button 은 그대로, 바깥 틀만 당긴다(버튼 안쪽 여백 14px - 줄 첫 글자 6px) */}
        {more ? <div className="-ml-2">{more}</div> : null}
      </ReportCard>
      </div>
    );
  }
  return (
    <section aria-label={title} className="flex min-w-0 flex-col gap-2">
      <h2 className="text-base font-medium text-fg">{title}<span className="ml-2 text-sm font-normal text-fg-muted tabular-nums">{by.groups.length}</span></h2>
      {by.groups.length === 0 ? <p className="text-sm text-fg-muted">{t("impact.features.none")}</p> : (
        <ul ref={measure} aria-label={title} className={cn("grid min-w-0 items-start gap-3", CARD_GRID[fitCols(width, CARD_MIN, 12, wide ? 3 : 2)])}>
          {(all || !limit ? by.groups : by.groups.slice(0, limit)).map((g) => <FeatureCard key={g.feature.id} g={g} nameOf={nameOf} mark={markOf(g)} />)}
        </ul>
      )}
      {/* 질문 화면에서는 답이 먼저 — 기능 카드는 앞 몇 개만, 나머지는 펼쳐서. 글자를 카드 왼쪽 끝에 맞춰 버튼 안쪽 여백만큼 당긴다 */}
      {more ? <div className="-ml-3">{more}</div> : null}
      {by.groups.length > 0 && by.outside > 0 ? <p className="text-xs text-fg-muted">{t("impact.features.outside", { count: by.outside })}</p> : null}
    </section>
  );
}
