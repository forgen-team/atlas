import { useMemo } from "react";
import type { ImpactNode, ImpactRun } from "@/src/pages/code/impact/api";
import { useT } from "@/src/shared/i18n";
import { featureOfTarget, useFeatures, type Feature, type FeatureDetail } from "./api";

/** 화면 여정의 업무 이름: 모델·코드 문구 이름(named), 아니면 화면 제목, 둘 다 없으면 ""(함수 이름은 쓰지 않는다). */
export function journeyName(j: { name: string; named?: boolean; screen?: string }): string {
  return j.named ? j.name : (j.screen ?? "");
}

/** 업무 이름이 없을 때 보일 파일 이름(작게). */
export const fileName = (file: string) => file.split("/").pop() ?? file;

/** HTTP 호출 근거("POST /a/${id} → /a/:id")가 부르는 API — "POST /a/:id". */
export function calledApi(n: ImpactNode): string | null {
  const d = n.via?.kind === "http" ? n.via.detail : undefined;
  if (!d) { return null; }
  const method = d.split(" ")[0] ?? "";
  const path = d.split("→").pop()?.trim() ?? "";
  return method && path.startsWith("/") ? `${method} ${path}` : null;
}

/**
 * 영향 결과의 한 곳을 사람이 읽는 이름으로: 그 파일의 이름 붙은 화면 → 부르는 API 의 기능 → 그 파일이 든 기능 → "API …".
 * 이름을 못 찾으면 null(파일 이름을 작게). 코드 이름(함수·경로)은 펼친 곳에만 둔다.
 */
export function nodeName(features: Feature[], n: ImpactNode, t: (api: string) => string): string | null {
  const file = `${n.source}:${n.path}`;
  for (const f of features) {
    const j = (f.journeys ?? []).find((x) => x.named && x.file === file);
    if (j) { return j.name; }
  }
  const api = calledApi(n);
  if (api) {
    const owner = features.find((f) => f.routes.some((r) => r.label === api));
    return owner ? owner.name : t(api);
  }
  const owner = featureOfTarget(features, n.symbol ? `${n.source}:${n.symbol}` : file);
  return owner ? owner.name : null;
}

/** 결과 머리: 누른 고칠 곳(API·화면) 이름, 없으면 대상이 이 기능의 API 인지 보고, 아니면 기능 이름. */
export function runTitle(f: FeatureDetail, run: ImpactRun, t: (api: string) => string): string {
  const target = run.input.targets?.[0] ?? "";
  const route = f.routes.find((r) => r.target === target || r.key === target);
  if (route) { return t(route.label); }
  const j = (f.journeys ?? []).find((x) => x.file === target);
  if (j) { return journeyName(j) || fileName(j.file); }
  return f.name;
}

/** 이 작업 공간 기능 목록으로 영향 결과의 이름을 짓는 함수와 결과 머리. */
export function useResultNames(ws: string, f: FeatureDetail): { nameOf: (n: ImpactNode) => string | null; title: (run: ImpactRun) => string } {
  const features = useFeatures(ws || null).data?.features;
  const tr = useT();
  return useMemo(() => {
    const api = (label: string) => tr("features.impact.api", { api: label });
    return { nameOf: (n: ImpactNode) => nodeName(features ?? [], n, api), title: (run: ImpactRun) => runTitle(f, run, api) };
  }, [features, tr, f]);
}
