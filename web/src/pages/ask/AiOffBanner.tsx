import { InlineMessage } from "@forgen-team/ui";
import { effectiveProvider, useLlmSettings } from "@/src/pages/settings/api";
import { AppLink } from "@/src/shared/lib/AppLink";
import { useT } from "@/src/shared/i18n";
import { useReadOnly } from "@/src/shared/lib/read-only";
import type { Answer } from "./api";
import { aiOff } from "./TurnView";

/** Witems 셸의 AI·키 설정(셸 전체 경로 — 앱 basePath 밖이라 전체 이동). */
const WITEMS_AI_SETTINGS = "/settings/ai";

const linkClass = "text-accent-text underline-offset-2 hover:underline";

/** AI 꺼짐 배너(재설계 §3-4 오류): 머리 아래 1개. S `AI 켜기` → 설정 › AI·외부 전송, W `Witems 설정 열기`. */
export function AiOffBanner() {
  const t = useT();
  const readOnly = useReadOnly();
  return (
    <div role="status" aria-label={t("ask.ai_off.label")}>
      <InlineMessage tone="warning">
        {t("ask.ai_off.text")}{" "}
        {__WITEMS__ && readOnly
          ? <a href={WITEMS_AI_SETTINGS} className={linkClass}>{t("ask.ai_off.witems")}</a>
          : <AppLink to="/settings/ai" className={linkClass}>{t("ask.ai_off.turn_on")}</AppLink>}
      </InlineMessage>
    </div>
  );
}

/** 배너를 띄울까: 단독판은 AI 공급자가 '없음'이면, 둘 다 지금 보이는 답이 AI 꺼짐으로 근거 묶음만 왔으면. */
export function useAiOff(ws: string, answers: ReadonlyArray<Answer | null | undefined>): boolean {
  const readOnly = useReadOnly();
  const settings = useLlmSettings(ws);
  const providerOff = !readOnly && !!settings.data && effectiveProvider(settings.data) === "none";
  return providerOff || answers.some((a) => aiOff(a));
}
