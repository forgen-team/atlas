import { useState } from "react";
import { useNavigate, useSearchParams } from "react-router-dom";
import { Button, Checkbox, List, ListRow, Menu, Section, Select, Sheet, TextField } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { FocusIn } from "@/src/shared/ui/FocusIn";
import { PLAN_KINDS, type PlanKind } from "./collect-plan-api";
import { sourceSummary, type PlanDraft, type SourceDraft } from "./collect-plan-form";
import { emptyExtForm, fieldPlaceholder, KIND_FIELDS, kindName, validateExtForm } from "./extForm";

export type Suggestion = { workspace: string; repos: string[] } | null;
type SetSource = (kind: PlanKind, s: SourceDraft) => void;

/** Bitbucket PR: 고른 저장소의 origin 이 bitbucket 이면 그 워크스페이스·저장소로 채운다(직접 고칠 수 있음). */
function withSuggestion(s: SourceDraft, suggestion: Suggestion): SourceDraft {
  return suggestion ? { ...s, fields: { ...s.fields, workspace: suggestion.workspace, repos: suggestion.repos.join(", ") } } : s;
}

/** 켠 종류의 필드 검증(extForm 규칙). 키는 필드 이름. */
export function sourceErrors(kind: PlanKind, s: SourceDraft): Record<string, string> {
  return validateExtForm({ ...emptyExtForm(kind), name: kind, fields: s.fields });
}

/** 한 종류의 입력칸들 — 라벨에 종류 이름을 붙여 같은 화면에 여러 종류가 있어도 구분된다. */
function SourceFields({ kind, source, errors, suggestion, onChange }: {
  kind: PlanKind; source: SourceDraft; errors: Record<string, string>; suggestion: Suggestion; onChange: (s: SourceDraft) => void;
}) {
  const t = useT();
  return (
    <div className="flex flex-col gap-3">
      {kind === "bitbucket-claude" && suggestion ? (
        <div className="flex flex-wrap items-center gap-2 text-xs text-fg-muted">
          <span>{t("settings.collect.found", { workspace: suggestion.workspace, repos: suggestion.repos.join(", ") })}</span>
          <Button size="sm" onClick={() => onChange(withSuggestion(source, suggestion))}>{t("settings.collect.fill")}</Button>
        </div>
      ) : null}
      {KIND_FIELDS[kind].map((def) => (
        <TextField key={def.key} label={`${kindName(kind)} ${t(def.label)}`} placeholder={fieldPlaceholder(def)}
          value={source.fields[def.key] ?? ""} errorMessage={errors[def.key]} invalid={!!errors[def.key]}
          inputProps={{ type: def.type ?? "text", spellCheck: false }}
          onValueChange={({ value }) => onChange({ ...source, fields: { ...source.fields, [def.key]: value } })} />
      ))}
    </div>
  );
}

/** 새 작업 공간의 `외부 소스 (선택)`(시안 scrNewWs): 종류마다 체크, 켜면 그 자리에 입력칸. */
export function PlanSourceChecks({ draft, errors, suggestion, setSource }: { draft: PlanDraft; errors: Record<string, string>; suggestion: Suggestion; setSource: SetSource }) {
  const t = useT();
  const toggle = (kind: PlanKind, on: boolean) => {
    const s = draft.sources[kind];
    const empty = !s.fields.workspace && !s.fields.repos;
    setSource(kind, kind === "bitbucket-claude" && on && empty ? withSuggestion({ ...s, on }, suggestion) : { ...s, on });
  };
  const errorsOf = (kind: PlanKind) => Object.fromEntries(Object.entries(errors).filter(([k]) => k.startsWith(`${kind}.`)).map(([k, v]) => [k.slice(kind.length + 1), v]));
  return (
    <Section title={t("settings.collect.ext_optional")}>
      <div className="flex flex-col gap-3">
        {PLAN_KINDS.map((kind) => (
          <div key={kind} className="flex flex-col gap-2">
            <Checkbox label={kindName(kind)} checked={draft.sources[kind].on} onCheckedChange={(on) => toggle(kind, on)} />
            {draft.sources[kind].on ? (
              <div className="pl-6"><SourceFields kind={kind} source={draft.sources[kind]} errors={errorsOf(kind)} suggestion={suggestion} onChange={(s) => setSource(kind, s)} /></div>
            ) : null}
          </div>
        ))}
      </div>
    </Section>
  );
}

interface SheetState { kind: PlanKind; source: SourceDraft }

/** 외부 소스 추가·고치기 시트(?new=1 = 추가). 확인하면 구성 초안에 넣는다 — 저장은 [구성 저장]. */
function SourceSheet({ open, title, fixed, initial, kinds, suggestion, onClose, onSubmit }: {
  open: boolean; title: string; fixed: boolean; initial: SheetState; kinds: PlanKind[]; suggestion: Suggestion;
  onClose: () => void; onSubmit: (v: SheetState) => void;
}) {
  const t = useT();
  const [value, setValue] = useState<SheetState>(initial);
  const [errors, setErrors] = useState<Record<string, string>>({});
  const submit = () => {
    const found = sourceErrors(value.kind, value.source);
    setErrors(found);
    if (Object.keys(found).length === 0) { onSubmit(value); }
  };
  const footer = <div className="flex justify-end gap-2"><Button onClick={onClose}>{t("settings.cancel")}</Button><Button variant="primary" onClick={submit}>{fixed ? t("settings.collect.change") : t("settings.source_add")}</Button></div>;
  return (
    <Sheet open={open} onOpenChange={(o) => { if (!o) { onClose(); } }} title={title} desktop="side" footer={footer}>
      <FocusIn><div className="flex flex-col gap-3">
        {fixed ? null : (
          <Select label={t("settings.kind")} value={value.kind} options={kinds.map((k) => ({ value: k, label: kindName(k) }))}
            onValueChange={(k) => { setErrors({}); setValue({ kind: k as PlanKind, source: { on: true, fields: {}, rest: {} } }); }} />
        )}
        <SourceFields kind={value.kind} source={value.source} errors={errors} suggestion={suggestion} onChange={(source) => setValue({ ...value, source })} />
      </div></FocusIn>
    </Sheet>
  );
}

function SourceRows({ draft, onEdit, onRemove }: { draft: PlanDraft; onEdit: (k: PlanKind) => void; onRemove: (k: PlanKind) => void }) {
  const t = useT();
  const on = PLAN_KINDS.filter((k) => draft.sources[k].on);
  if (on.length === 0) { return <p className="py-2 text-sm text-fg-muted">{t("settings.ext_none")}</p>; }
  return (
    <List aria-label={t("settings.ext_sources")}>
      {on.map((kind) => (
        <ListRow key={kind} title={kindName(kind)} meta={sourceSummary(kind, draft.sources[kind])} onClick={() => onEdit(kind)}
          trailing={<Menu label={t("settings.actions_of", { name: kindName(kind) })} items={[
            { key: "edit", label: t("settings.collect.edit"), onSelect: () => onEdit(kind) },
            { key: "remove", label: t("settings.collect.remove_source"), onSelect: () => onRemove(kind) },
          ]} />} />
      ))}
    </List>
  );
}

/** 작업 공간(W)의 `외부 소스` 구역: 고른 종류 행 + 행 ⋯ + 구역 머리 `외부 소스 추가`(시트 ?new=1). */
export function PlanSourcesSection({ wsPath, draft, suggestion, setSource }: { wsPath: string; draft: PlanDraft; suggestion: Suggestion; setSource: SetSource }) {
  const t = useT();
  const [params] = useSearchParams();
  const navigate = useNavigate();
  const [editing, setEditing] = useState<PlanKind | null>(null);
  const free = PLAN_KINDS.filter((k) => !draft.sources[k].on);
  const adding = params.get("new") === "1" && free.length > 0;
  const close = () => { setEditing(null); if (adding) { navigate(wsPath, { replace: true }); } };
  const put = ({ kind, source }: SheetState) => { setSource(kind, { ...source, on: true }); close(); };
  const action = free.length > 0 ? <Button asChild size="sm"><AppLink to={`${wsPath}?new=1`}>{t("settings.ext_add")}</AppLink></Button> : null;
  return (
    <Section title={t("settings.ext_sources")} action={action}>
      <SourceRows draft={draft} onEdit={setEditing} onRemove={(k) => setSource(k, { ...draft.sources[k], on: false })} />
      {adding ? <SourceSheet key="new" open title={t("settings.ext_add")} fixed={false} kinds={free} suggestion={suggestion}
        initial={{ kind: free[0]!, source: { on: true, fields: {}, rest: {} } }} onClose={close} onSubmit={put} /> : null}
      {editing ? <SourceSheet key={editing} open title={t("settings.collect.source_settings", { name: kindName(editing) })} fixed kinds={[editing]} suggestion={suggestion}
        initial={{ kind: editing, source: draft.sources[editing] }} onClose={close} onSubmit={put} /> : null}
    </Section>
  );
}
