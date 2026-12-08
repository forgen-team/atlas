import { t } from "@/src/shared/i18n";
import type { PlanApplied, PlanRun, PlanWorkspace } from "./collect-plan-api";
import { requestStage, wStages } from "./CollectNowW";
import { ago, mb, type Health, type Step, type StepState } from "./parts";

/** 수집 구성(W) 한 작업 공간의 문제들: 맥이 적용하다 만난 것 + 마지막 수집·올리기 실패. */
export function planProblems(ws: PlanWorkspace): string[] {
  const out = [...(ws.applied?.errors ?? [])];
  const run = ws.run;
  if (run?.error) { out.push(run.error); }
  else if (run?.upload && !run.upload.ok) { out.push(t("settings.collect.upload_failed", { error: run.upload.error ?? "" }).trim()); }
  if (run?.collectError) { out.push(t("settings.collect.collect_problem", { error: run.collectError })); }
  return out;
}

export function planHealth(ws: PlanWorkspace): Health {
  if (ws.paused || !ws.applied) { return "idle"; }
  return planProblems(ws).length > 0 ? "warn" : "ok";
}

/** 행 meta(시안): `저장소 5 · 마지막 수집 3시간 전 · 정상/실패 1/일시 중지`. */
export function planMeta(ws: PlanWorkspace, now?: number): string {
  const problems = planProblems(ws).length;
  const state = ws.paused ? t("settings.paused") : !ws.applied ? t("settings.plan.not_received") : problems > 0 ? t("settings.failed_n", { count: problems }) : t("settings.ok");
  const last = ws.run ? ago(ws.run.at, now) : t("settings.not_yet");
  const asked = ws.request ? ` · ${t("settings.collect.now_stage", { stage: wStages()[requestStage([ws.request])] ?? "" })}` : "";
  return `${t("settings.ws_meta", { repos: ws.repos.length, last, state })}${asked}`;
}

const steps = () => [t("settings.step.collect"), t("settings.step.analyze"), t("settings.step.upload")] as const;

/** 단계 `수집 → 분석 → 올림`: 수집은 맥 실행이 있으면 끝남(올리기 전에 실패하면 실패), 올림은 업로드 결과. */
export function planSteps(run: PlanRun | null): Step[] {
  const [collect, analyze, upload] = steps();
  if (!run) { return [collect, analyze, upload].map((label) => ({ label, state: "none" })); }
  const up = run.upload;
  const collected: StepState = run.error && !up ? "failed" : "done";
  const uploaded: StepState = up ? (up.ok ? "done" : "failed") : "none";
  return [
    { label: collect, state: collected },
    { label: analyze, state: collected === "done" ? "done" : "none" },
    { label: upload, state: uploaded },
  ];
}

export function appliedLine(a: PlanApplied): string {
  const changed = a.added + a.enabled + a.disabled + a.updated > 0
    ? ` ${t("settings.collect.applied_changes", { added: a.added, enabled: a.enabled, disabled: a.disabled, updated: a.updated })}` : "";
  const made = `${a.created ? ` · ${t("settings.collect.created_on_mac")}` : ""}${a.renamed ? ` · ${t("settings.collect.renamed")}` : ""}`;
  return `${t("settings.collect.applied", { ago: ago(a.at), made, repos: a.repos, sources: a.sources })}${changed}`;
}

export function runLine(run: PlanRun): string {
  const parts = [t("settings.collect.run_seconds", { seconds: run.collectSeconds.toFixed(0) })];
  const up = run.upload;
  if (up?.ok && up.same) { parts.push(t("settings.collect.run_same")); }
  else if (up?.ok) { parts.push(t("settings.collect.run_upload", { size: mb(up.size), gz: mb(up.gzSize), seconds: up.seconds.toFixed(0) })); }
  return parts.join(" · ");
}
