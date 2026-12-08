import { Fragment } from "react";
import { getLang, t, useT, type MessageKey } from "@/src/shared/i18n";
import { cn } from "@/src/shared/lib/cn";

/** 상태 점(시안 sdot): 정상 · 문제 있음 · 아직 없음(멈춤 포함). */
export type Health = "ok" | "warn" | "idle";

const DOT: Record<Health, string> = { ok: "bg-success", warn: "bg-warning", idle: "bg-line" };
const DOT_LABEL: Record<Health, MessageKey> = { ok: "settings.ok", warn: "settings.collect.health.warn", idle: "settings.not_yet" };

export function StatusDot({ health }: { health: Health }) {
  const tr = useT();
  return <span role="img" aria-label={tr(DOT_LABEL[health])} className={cn("inline-block size-2 shrink-0 rounded-full", DOT[health])} />;
}

export type StepState = "done" | "failed" | "running" | "none";

export interface Step {
  label: string;
  state: StepState;
}

const STEP_CLASS: Record<StepState, string> = { done: "text-success", failed: "text-danger", running: "text-accent-text", none: "text-fg-muted" };
const STEP_WORD: Record<StepState, MessageKey> = {
  done: "settings.collect.step.done", failed: "settings.collect.step.failed", running: "settings.collect.step.running", none: "settings.collect.step.none",
};

/** 단계 `수집 → 분석 → 올림` 의 마지막 결과(시안 pipe). */
export function Pipeline({ steps, last }: { steps: Step[]; last?: string }) {
  const tr = useT();
  return (
    <p className="flex flex-wrap items-center gap-2 text-sm">
      {steps.map((s, i) => (
        <Fragment key={s.label}>
          {i > 0 ? <span aria-hidden="true" className="text-fg-muted">→</span> : null}
          <span className={STEP_CLASS[s.state]}>{s.label}<span className="sr-only"> {tr(STEP_WORD[s.state])}</span></span>
        </Fragment>
      ))}
      {last ? <span className="text-fg-muted">{tr("settings.collect.last", { last })}</span> : null}
    </p>
  );
}

/** "방금 · 12분 전 · 3시간 전 · 어제 23:10 · 11월 24일"(화면 언어). 읽을 수 없으면 그대로. */
export function ago(iso: string | null | undefined, now: number = Date.now()): string {
  if (!iso) { return ""; }
  const at = new Date(iso);
  const ms = at.getTime();
  if (Number.isNaN(ms)) { return iso; }
  const min = Math.floor((now - ms) / 60_000);
  const locale = getLang() === "ko" ? "ko-KR" : "en-US";
  if (min < 1) { return t("settings.collect.just_now"); }
  if (min < 60) { return t("settings.collect.min_ago", { count: min }); }
  if (min < 24 * 60) { return t("settings.collect.hours_ago", { count: Math.floor(min / 60) }); }
  if (min < 48 * 60) { return t("settings.collect.yesterday", { time: at.toLocaleTimeString(locale, { hour: "2-digit", minute: "2-digit", hour12: false }) }); }
  return at.toLocaleDateString(locale, { month: "long", day: "numeric" });
}

export const mb = (n?: number) => `${((n ?? 0) / (1 << 20)).toFixed(1)} MB`;

/** 맥 터미널 주소 → Witems 의 같은 화면(새 탭). `https://witems.example.com/apps-api/atlas` → `https://witems.example.com/apps/atlas/settings/collect`. */
export function witemsCollectUrl(target: string | undefined): string | null {
  if (!target) { return null; }
  try {
    return `${new URL(target).origin}/apps/atlas/settings/collect`;
  } catch (err) {
    console.warn("atlas: bad Witems address", err);
    return null;
  }
}

/** 결정 4: Witems 구성을 따르는 자리의 [Witems 에서 열기] 링크. */
export function OpenInWitems({ target }: { target: string | undefined }) {
  const tr = useT();
  const href = witemsCollectUrl(target);
  if (!href) { return null; }
  return <a href={href} target="_blank" rel="noopener noreferrer" className="ml-1 text-accent-text underline-offset-2 hover:underline">{tr("settings.collect.open_in_witems")}</a>;
}
