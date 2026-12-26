import { Section, TextField } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { READ_ONLY_REASON } from "@/src/shared/lib/read-only";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";

/** 여정 설명 지점(L9) — 이 지점이 꺼져 있으면 자동 생성 개수·재시도 상한 입력도 끈다. */
export const JOURNEY_POINT = "L9";

/** 자동 생성 회당 개수(journeyAutoLimit)와 재시도 상한(journeyRetryLimit). */
export interface JourneyAutoValue {
  journeyAutoLimit: number;
  journeyRetryLimit: number;
}

const num = { type: "number", min: 1, inputMode: "numeric" } as const;

/** S: AI 설정 폼 안의 회당 개수 + 재시도 상한 입력(L9·공급자가 꺼져 있으면 비활성). */
export function JourneyAutoField({ value, onChange, disabled }: { value: JourneyAutoValue; onChange: (v: Partial<JourneyAutoValue>) => void; disabled: boolean }) {
  const t = useT();
  return (
    <div className="grid gap-3 sm:grid-cols-2">
      <TextField label={t("settings.ai.journey_auto")} value={String(value.journeyAutoLimit)} onValueChange={({ value: v }) => onChange({ journeyAutoLimit: Number(v) || 0 })} disabled={disabled}
        description={t("settings.ai.journey_auto_when", { point: t("settings.ai.point.L9") })} inputProps={num} />
      <TextField label={t("settings.ai.journey_retry")} value={String(value.journeyRetryLimit)} onValueChange={({ value: v }) => onChange({ journeyRetryLimit: Number(v) || 0 })} disabled={disabled}
        description={t("settings.ai.journey_retry_hint")} inputProps={num} />
    </div>
  );
}

/** W: 맥에서 정한 값을 읽기 전용으로 보이고 이유 한 줄(재설계 §2-6). */
export function JourneyAutoReadOnly({ value, enabled }: { value: JourneyAutoValue; enabled: boolean }) {
  const t = useT();
  return (
    <Section title={t("settings.ai.journey")}>
      <div className="flex flex-col gap-3">
        <div className="grid gap-3 sm:grid-cols-2">
          <TextField label={t("settings.ai.journey_auto")} value={String(value.journeyAutoLimit)} readOnly disabled={!enabled} description={t("settings.ai.journey_auto_hint")} inputProps={{ type: "number" }} />
          <TextField label={t("settings.ai.journey_retry")} value={String(value.journeyRetryLimit)} readOnly disabled={!enabled} description={t("settings.ai.journey_retry_hint")} inputProps={{ type: "number" }} />
        </div>
        <ReadOnlyNote>{READ_ONLY_REASON.settings}</ReadOnlyNote>
      </div>
    </Section>
  );
}
