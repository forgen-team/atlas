import { List, ListRow, Menu } from "@wooo-jin/ui";
import { describeError } from "@/src/shared/api/client";
import { usePullSource, useTestSource } from "@/src/shared/api/atlas";
import type { Source, SourceScope } from "@/src/shared/api/types";
import { t, useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { EXTERNAL_KINDS, kindName } from "./extForm";
import { ago, StatusDot, type Health } from "./parts";

export const isGit = (s: Source) => (s.kind ?? "git") === "git";

function kindLabel(source: Source): string {
  const kind = source.kind ?? "git";
  if (kind === "git") { return t("settings.repo"); }
  return (EXTERNAL_KINDS as string[]).includes(kind) ? kindName(kind as (typeof EXTERNAL_KINDS)[number]) : kind;
}

const health = (s: Source): Health => (s.lastError ? "warn" : s.lastOkAt ? "ok" : "idle");

/** 커서: 시각 같은 짧은 값은 그대로, 내부 상태(JSON)는 사람이 읽을 말로. */
export function cursorLabel(cursor: string | null | undefined) {
  if (!cursor) { return null; }
  if (cursor.trimStart().startsWith("{")) { return ` · ${t("settings.collect.resumes")}`; }
  return <> · {t("settings.collect.cursor")} <code>{cursor.slice(0, 24)}</code></>;
}

function SourceMeta({ source }: { source: Source }) {
  const tr = useT();
  return (
    <>
      {isGit(source) ? `${source.path ?? ""} · ` : `${kindLabel(source)} · `}
      {source.lastOkAt ? tr("settings.collect.last_ok", { ago: ago(source.lastOkAt) }) : tr("settings.collect.never_collected")}
      {cursorLabel(source.cursor)}
      {source.enabled ? null : ` · ${tr("settings.collect.off")}`}
      {source.lastError ? <span className="text-danger"> · {tr("settings.collect.error", { error: source.lastError })}</span> : null}
    </>
  );
}

function scopeLine(scope: SourceScope): string {
  const warn = scope.warnings?.length ? ` · ${t("settings.collect.scope_warn", { warnings: scope.warnings.join(" · ") })}` : "";
  return `${t("settings.collect.scope", { account: scope.account, count: scope.items })}${warn}`;
}

/** 외부 소스 행 ⋯ `연결 시험`·`지금 가져오기`(재설계 §2-10) — 결과는 알림으로. */
function ExternalRow({ source, workspaceId }: { source: Source; workspaceId: string }) {
  const tr = useT();
  const test = useTestSource(workspaceId);
  const pull = usePullSource(workspaceId);
  const fail = (err: unknown) => notify(`${source.name}: ${describeError(err)}`, "error");
  const items = [
    { key: "test", label: tr("settings.collect.test"), disabled: test.isPending, onSelect: () => test.mutate(source.id, { onSuccess: (s) => notify(scopeLine(s)), onError: fail }) },
    { key: "pull", label: tr("settings.collect.pull"), disabled: pull.isPending, onSelect: () => pull.mutate(source.id, { onSuccess: () => notify(tr("settings.collect.pull_started", { name: source.name })), onError: fail }) },
  ];
  return (
    <ListRow leading={<StatusDot health={health(source)} />} title={source.name} meta={<SourceMeta source={source} />} metaLines={2}
      trailing={<Menu label={tr("settings.actions_of", { name: source.name })} items={items} />} />
  );
}

/** 저장소(git 폴더) 또는 외부 소스 목록(S). */
export function SourceList({ sources, workspaceId, label }: { sources: Source[]; workspaceId: string; label: string }) {
  return (
    <List aria-label={label}>
      {sources.map((s) => (isGit(s)
        ? <ListRow key={s.id} leading={<StatusDot health={health(s)} />} title={s.name} meta={<SourceMeta source={s} />} metaLines={2} />
        : <ExternalRow key={s.id} source={s} workspaceId={workspaceId} />))}
    </List>
  );
}
