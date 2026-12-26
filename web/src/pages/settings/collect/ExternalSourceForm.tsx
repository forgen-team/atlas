import { useState, type FormEvent } from "react";
import { Button, InlineMessage, RadioGroup, Select, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useAddExternalSource } from "@/src/shared/api/atlas";
import type { ExternalKind } from "@/src/shared/api/types";
import { useT } from "@/src/shared/i18n";
import { emptyExtForm, envPlaceholder, EXTERNAL_KINDS, fieldPlaceholder, KIND_FIELDS, kindName, needsToken, noTokenNotice, toExternalInput, validateExtForm, type ExtFormValues } from "./extForm";

type Errors = Record<string, string>;
type Patch = (next: Partial<ExtFormValues>) => void;

/** 토큰은 서버가 키체인·봉인 저장소에 넣고 다시 보여 주지 않는다. 환경변수는 이름만 저장하고 수집할 때 읽는다. */
function SecretFields({ values, errors, patch }: { values: ExtFormValues; errors: Errors; patch: Patch }) {
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      <RadioGroup
        label={t("settings.collect.secret")}
        name="secretMode"
        value={values.secretMode}
        options={[{ value: "token", label: t("settings.collect.secret_token") }, { value: "envVar", label: t("settings.collect.secret_env") }]}
        onValueChange={(mode) => patch({ secretMode: mode as ExtFormValues["secretMode"] })}
      />
      {values.secretMode === "token" ? (
        <TextField label={t("settings.collect.token")} value={values.token} onValueChange={({ value }) => patch({ token: value })} errorMessage={errors.token} invalid={!!errors.token}
          description={t("settings.collect.token_hint")} inputProps={{ type: "password", autoComplete: "off" }} />
      ) : (
        <TextField label={t("settings.collect.secret_env")} placeholder={envPlaceholder(values.kind)} value={values.envVar} onValueChange={({ value }) => patch({ envVar: value })} errorMessage={errors.envVar} invalid={!!errors.envVar}
          inputProps={{ spellCheck: false }} />
      )}
    </div>
  );
}

function KindFields({ values, errors, patch }: { values: ExtFormValues; errors: Errors; patch: Patch }) {
  const t = useT();
  return (
    <>
      {KIND_FIELDS[values.kind].map((def) => (
        <TextField
          key={`${values.kind}-${def.key}`}
          label={t(def.label)}
          placeholder={fieldPlaceholder(def)}
          value={values.fields[def.key] ?? ""}
          onValueChange={({ value }) => patch({ fields: { ...values.fields, [def.key]: value } })}
          errorMessage={errors[def.key]}
          invalid={!!errors[def.key]}
          inputProps={{ type: def.type ?? "text", spellCheck: false }}
        />
      ))}
    </>
  );
}

/** 외부 소스 추가(Bitbucket·GitHub·Jira·Confluence·Slack·Notion, 그리고 토큰 없는 Claude 연결·gh 로그인 종류). 추가한 뒤 목록 행의 ‘연결 시험’으로 권한을 확인한다. */
export function ExternalSourceForm({ workspaceId, onDone }: { workspaceId: string; onDone: () => void }) {
  const t = useT();
  const [values, setValues] = useState<ExtFormValues>(emptyExtForm);
  const [errors, setErrors] = useState<Errors>({});
  const add = useAddExternalSource(workspaceId);
  const patch: Patch = (next) => setValues((prev) => ({ ...prev, ...next }));

  function submit(event: FormEvent) {
    event.preventDefault();
    const found = validateExtForm(values);
    setErrors(found);
    if (Object.keys(found).length > 0) { return; }
    add.mutate(toExternalInput(values), { onSuccess: onDone });
  }

  return (
    <form onSubmit={submit} noValidate aria-label={t("settings.ext_add")} className="flex flex-col gap-3">
      <Select
        label={t("settings.kind")}
        value={values.kind}
        options={EXTERNAL_KINDS.map((kind) => ({ value: kind, label: kindName(kind) }))}
        onValueChange={(value) => { setErrors({}); patch({ kind: value as ExternalKind, fields: {} }); }}
      />
      <TextField label={t("settings.name")} placeholder={t("settings.collect.name_example", { kind: kindName(values.kind) })} value={values.name} onValueChange={({ value }) => patch({ name: value })} errorMessage={errors.name} invalid={!!errors.name} />
      <KindFields values={values} errors={errors} patch={patch} />
      {needsToken(values.kind)
        ? <SecretFields values={values} errors={errors} patch={patch} />
        : <p className="text-xs text-fg-muted">{noTokenNotice(values.kind)}</p>}
      {add.error ? <InlineMessage tone="danger">{describeError(add.error)}</InlineMessage> : null}
      <div className="flex gap-2">
        <Button type="submit" variant="primary" disabled={add.isPending}>{add.isPending ? t("settings.adding") : t("settings.source_add")}</Button>
        <Button onClick={onDone}>{t("settings.cancel")}</Button>
      </div>
    </form>
  );
}
