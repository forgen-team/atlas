import { InlineMessage, RadioGroup, Section, TextField } from "@forgen-team/ui";
import { type MessageKey, useT } from "@/src/shared/i18n";
import { READ_ONLY_REASON } from "@/src/shared/lib/read-only";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import type { OutputLanguage } from "./api";

const NAMES: Record<OutputLanguage, MessageKey> = { en: "settings.ai.lang_en", ko: "settings.ai.lang_ko" };

/** 환경 변수 ATLAS_OUTPUT_LANG 이 있으면 고른 값보다 먼저 적용됨을 한 줄로. */
function EnvNote({ env }: { env?: OutputLanguage }) {
  const t = useT();
  if (!env) { return null; }
  return <InlineMessage tone="neutral">{t("settings.ai.output_lang_env", { env })}</InlineMessage>;
}

/** S: AI 설정 폼 안의 출력 언어 고르기(폼과 함께 저장). */
export function OutputLanguageField({ value, env, onChange }: { value: OutputLanguage; env?: OutputLanguage; onChange: (v: OutputLanguage) => void }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      <RadioGroup label={t("settings.ai.output_lang")} name="outputLanguage" value={value} onValueChange={(v) => onChange(v as OutputLanguage)} options={(Object.keys(NAMES) as OutputLanguage[]).map((v) => ({ value: v, label: t(NAMES[v]) }))} description={t("settings.ai.output_lang_hint")} />
      <EnvNote env={env} />
    </div>
  );
}

/** W: 맥에서 정한 출력 언어를 읽기 전용으로 보이고 이유 한 줄(재설계 §2-6). */
export function OutputLanguageReadOnly({ value }: { value: OutputLanguage }) {
  const t = useT();
  return (
    <Section title={t("settings.ai.output_lang")}>
      <div className="flex flex-col gap-3">
        <TextField label={t("settings.ai.output_lang_field")} value={NAMES[value] ? t(NAMES[value]) : value} readOnly description={t("settings.ai.output_lang_hint")} />
        <ReadOnlyNote>{READ_ONLY_REASON.settings}</ReadOnlyNote>
      </div>
    </Section>
  );
}
