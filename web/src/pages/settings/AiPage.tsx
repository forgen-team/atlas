import { useEffect } from "react";
import { ErrorState, List, ListRow, ListSkeleton, Section } from "@forgen-team/ui";
import { useLocation } from "react-router-dom";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { useReadOnly, WITEMS_REASON } from "@/src/shared/lib/read-only";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { EgressLog } from "./EgressLog";
import { effectiveProvider, useLlmSettings } from "./api";
import { EgressSection } from "./EgressSection";
import { JOURNEY_POINT, JourneyAutoReadOnly } from "./JourneyAutoField";
import { LlmSection } from "./LlmSection";
import { OutputLanguageReadOnly } from "./OutputLanguageField";

/** Witems 셸의 설정 화면(앱 밖) — AI 계정·키는 셸이 정한다. */
function witemsSettingsHref(): string {
  return `${globalThis.location?.origin ?? ""}/settings`;
}

/** W: 이 앱의 AI 계정은 Witems 설정에서 정한다(재설계 §2-6). */
function WitemsAccount() {
  const t = useT();
  return (
    <Section title={t("settings.ai.account")}>
      <List aria-label={t("settings.ai.account")}>
        <ListRow title={t("settings.ai.account_row")} meta={WITEMS_REASON.aiAccount} href={witemsSettingsHref()} external />
      </List>
    </Section>
  );
}

/** W: 맥이 정한 여정 설명 자동 생성 개수(읽기 전용). */
function WitemsJourneyAuto({ ws }: { ws: string }) {
  const s = useLlmSettings(ws).data;
  if (!s) { return null; }
  const on = effectiveProvider(s) !== "none" && s.points.some((p) => p.point === JOURNEY_POINT && p.enabled);
  return <JourneyAutoReadOnly value={s} enabled={on} />;
}

/** W: 맥이 정한 AI 출력 언어(읽기 전용). */
function WitemsOutputLanguage({ ws }: { ws: string }) {
  const s = useLlmSettings(ws).data;
  return s ? <OutputLanguageReadOnly value={s.outputLanguage} /> : null;
}

/** 주소의 `#ai-…`(변경 영향의 "설정에서 바꾸기")로 그 항목까지 내린다 — 설정을 읽어 그려질 때까지 잠깐 기다린다. */
function useScrollToHash() {
  const { hash } = useLocation();
  useEffect(() => {
    const id = hash.slice(1);
    if (!id) { return; }
    const go = () => {
      const el = document.getElementById(id);
      el?.scrollIntoView?.({ block: "start" });
      return Boolean(el);
    };
    if (go()) { return; }
    const timer = setInterval(() => { if (go()) { clearInterval(timer); } }, 100);
    const stop = setTimeout(() => clearInterval(timer), 3000);
    return () => { clearInterval(timer); clearTimeout(stop); };
  }, [hash]);
}

/** ⑯ AI·외부 전송 `/settings/ai`: S = AI 공급자 / W = Witems AI 계정 행 → 외부로 나가는 것 → 전송 기록. */
export function AiPage() {
  usePageActions(null);
  useScrollToHash();
  // 표 두 개(외부로 나가는 것·전송 기록)가 있는 설정 — 표는 wide(정책 20 §7, 점검 A6)
  const readOnly = useReadOnly();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  if (isLoading) { return <ListSkeleton rows={4} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (!workspace) { return <SetupEmpty />; }
  return (
    <div className="flex w-full min-w-0 flex-col gap-8">
      <div id="ai-provider" className="flex scroll-mt-4 flex-col gap-8">
        {__WITEMS__ && readOnly ? <><WitemsAccount /><WitemsJourneyAuto ws={workspace.id} /><WitemsOutputLanguage ws={workspace.id} /></> : <LlmSection ws={workspace.id} />}
      </div>
      <div id="ai-consent" className="scroll-mt-4">
        <EgressSection ws={workspace.id} readOnly={readOnly} />
      </div>
      <EgressLog ws={workspace.id} />
    </div>
  );
}
