import type { ImpactGraph, ImpactInput, ImpactNode, PolicyLink } from "@/src/pages/code/impact/api";
import { featureOfTarget, type Feature } from "@/src/pages/features/api";
import { calledApi } from "@/src/pages/features/nodeNames";
import type { MessageKey, Params } from "@/src/shared/i18n";

type Translate = (key: MessageKey, params?: Params) => string;

/** 영향 결과의 한 곳이 든 기능: 그 파일의 이름 붙은 화면 → 부르는 API 의 기능 → 그 코드(심볼·파일)가 든 기능. */
export function featureOfNode(features: Feature[], n: ImpactNode): Feature | undefined {
  const file = `${n.source}:${n.path}`;
  const screen = features.find((f) => (f.journeys ?? []).some((j) => j.named && j.file === file));
  if (screen) { return screen; }
  const api = calledApi(n);
  if (api) {
    const owner = features.find((f) => f.routes.some((r) => r.label === api));
    if (owner) { return owner; }
  }
  return featureOfTarget(features, n.symbol ? `${n.source}:${n.symbol}` : file);
}

/** 기능 하나에 모인 결과: 바꾼 곳(seeds) · 영향(나머지) · 규칙 · 테스트. */
export interface FeatureImpactGroup {
  feature: Feature;
  changed: ImpactNode[];
  impacted: ImpactNode[];
  rules: PolicyLink[];
  tests: ImpactNode[];
  untested: number;
}

export interface ByFeature {
  groups: FeatureImpactGroup[];
  /** 어느 기능에도 들지 않은 곳 수 */
  outside: number;
}

/**
 * 결과를 기능별로 묶는다(변경 영향 결과의 첫 구역): 바꾼 곳이 든 기능 먼저, 그다음 영향 곳 수가 많은 순.
 * 규칙은 그 기능의 곳에 묶인 카드와 그 기능이 가진 카드, 테스트는 그 기능의 곳을 부르는 테스트 파일.
 */
export function groupByFeature(graph: ImpactGraph, features: Feature[]): ByFeature {
  const groups = new Map<string, FeatureImpactGroup>();
  const nodeFeature = new Map<string, string>();
  let outside = 0;
  const place = (n: ImpactNode, changed: boolean) => {
    const f = featureOfNode(features, n);
    if (!f) { outside++; return; }
    nodeFeature.set(n.id, f.id);
    let g = groups.get(f.id);
    if (!g) {
      g = { feature: f, changed: [], impacted: [], rules: [], tests: [], untested: 0 };
      groups.set(f.id, g);
    }
    (changed ? g.changed : g.impacted).push(n);
  };
  for (const n of graph.seeds) { place(n, true); }
  for (const n of graph.nodes) { place(n, false); }
  for (const p of graph.policies) {
    const id = nodeFeature.get(p.node);
    const owner = id ? groups.get(id) : [...groups.values()].find((g) => (g.feature.cards ?? []).includes(p.cardId));
    if (owner && !owner.rules.some((r) => r.cardId === p.cardId)) { owner.rules.push(p); }
  }
  for (const file of graph.tests.files) {
    const id = file.via ? nodeFeature.get(file.via.from) : undefined;
    const g = id ? groups.get(id) : undefined;
    if (g) { g.tests.push(file); }
  }
  for (const nodeId of graph.tests.untested) {
    const id = nodeFeature.get(nodeId);
    const g = id ? groups.get(id) : undefined;
    if (g) { g.untested++; }
  }
  const list = [...groups.values()].sort((a, b) => Number(b.changed.length > 0) - Number(a.changed.length > 0) || b.impacted.length - a.impacted.length);
  return { groups: list, outside };
}

/** 분석 이름(업무 이름 먼저): 파일·심볼은 그것이 든 기능 이름, 브랜치는 `브랜치 head`, PR 은 `PR #n`. 못 찾으면 서버 label. */
export function runName(input: ImpactInput, label: string, features: Feature[], t: Translate): string {
  if (input.kind === "diff" && input.head) { return t("impact.name.branch", { head: input.head }); }
  if (input.kind === "pr" && input.pr) { return t("impact.name.pr", { number: input.pr }); }
  const targets = input.targets ?? [];
  const names = [...new Set(targets.flatMap((x) => {
    const f = featureOfTarget(features, x);
    return f ? [f.name] : [];
  }))];
  const first = names[0];
  if (!first) { return label; }
  return names.length > 1 ? t("impact.name.more", { name: first, count: names.length - 1 }) : first;
}
