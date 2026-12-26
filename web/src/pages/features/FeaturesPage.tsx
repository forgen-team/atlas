import { useState, type ReactNode } from "react";
import { Button, ErrorState, ListSkeleton } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useReadOnly, WITEMS_REASON } from "@/src/shared/lib/read-only";
import { usePageActions, useScreenWidth } from "@/src/shared/lib/screen-chrome";
import { useNavigate } from "react-router-dom";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { ReadOnlyNote } from "@/src/shared/ui/ReadOnlyNote";
import { AiOffNote } from "@/src/shared/ui/AiOff";
import { AI_POINT, useAiPointOff } from "@/src/pages/settings/api";
import { windowDays } from "@/src/shared/lib/people";
import { useFeatures, useGroupFeatures, useNameFeatures, verbOf, type Feature } from "./api";
import { fileName, journeyName } from "./nodeNames";
import { GroupPane } from "./FeatureGroups";

const PAGE = 24;
const HANGUL = /[가-힣]/;
/** 카드에 이름을 보이는 챙길 사람 수 */
const CARD_PEOPLE = 2;

/**
 * 한 줄 흐름(업무 말): 부르는 화면 › 버튼 → 기능 동사 → 쓰는/읽는 표. 코드에서 읽은 것만, 사람 말로 된 것만.
 * 표는 주 API 사슬(흐름도와 같은 사슬)의 것 — 기능 전체 API 의 표를 섞으면 흐름도와 어긋난다.
 */
/** 주 API 를 부르는 화면에 업무 이름이 없으면 그 파일 이름(작게 보인다) — 함수 이름은 쓰지 않는다. */
export function flowFile(f: Feature): string | null {
  const j = f.journeys?.find((x) => x.routes.includes(f.main));
  if (!j || journeyName(j) || (j.screen && j.actions?.[0])) { return null; }
  return fileName(j.file);
}

export function flowLine(f: Feature, t: ReturnType<typeof useT>): string[] {
  const parts: string[] = [];
  // 주 API 를 부르는 화면만 — 다른 API 를 부르는 화면을 앞에 두면 흐름이 거짓말이 된다
  const j = f.journeys?.find((x) => x.routes.includes(f.main));
  if (j) {
    const button = j.actions?.[0];
    const screen = j.screen && button && j.screen !== button ? `${j.screen} › ${button}` : journeyName(j);
    // 코드 이름(MemoPanel, onClickEnd…)뿐인 화면은 업무 말 줄에 넣지 않는다 — 이름이 함수 이름이면(named=false) 빈 이름
    if (screen && HANGUL.test(screen)) { parts.push(screen); }
  }
  const main = f.routes.find((r) => r.key === f.main)?.label ?? "";
  // 기능 이름이 든 표(주문 기능 → 주문·주문내역)를 앞에 — 곁가지 표보다 기능이 바꾸는 것을 먼저 말한다
  const own = (name: string) => (name.includes(f.name) ? 0 : 1);
  const hangul = (f.mainTables ?? []).filter((x) => HANGUL.test(x.name)).sort((a, b) => own(a.name) - own(b.name));
  const writes = hangul.filter((x) => x.write).slice(0, 2).map((x) => x.name);
  // 읽기만 하는 흐름에 '저장·수정·삭제'를 붙이지 않는다(POST 로 조회만 하는 API)
  const verb = verbOf(main);
  const readOnly = (f.mainTables ?? []).length > 0 && !(f.mainTables ?? []).some((x) => x.write);
  parts.push(t(`features.flow.${readOnly && verb !== "read" ? "other" : verb}` as MessageKey, { name: f.name }));
  if (writes.length > 0) {
    parts.push(t("features.flow.writes", { tables: writes.join("·") }));
  } else if (hangul.length > 0) {
    parts.push(t("features.flow.reads", { tables: hangul.slice(0, 2).map((x) => x.name).join("·") }));
  }
  return parts;
}

/** 업무 이름이 없는 기능의 이름이 어디서 왔는지(API 경로 · 코드 낱말) — 설명은 툴팁과 스크린리더 글(sr-only)로. */
function NameBadge({ by }: { by?: string }) {
  const t = useT();
  const path = by === "path";
  const hint = t(path ? "features.name.path_hint" : "features.name.code_hint");
  return (
    <span title={hint} className="shrink-0 text-xs text-fg-muted">
      {t(path ? "features.name.path" : "features.name.code")}
      <span className="sr-only"> — {hint}</span>
    </span>
  );
}

function FeatureCard({ f, edit }: { f: Feature; edit?: ReactNode }) {
  const t = useT();
  const line = flowLine(f, t);
  const file = flowFile(f);
  const people = (f.people ?? []).slice(0, CARD_PEOPLE).map((p) => p.name);
  return (
    <li className="flex min-w-0 flex-col gap-2">
      <AppLink to={`/features/${encodeURIComponent(f.id)}`}
        className={cn("flex h-full min-w-0 flex-col gap-2 border border-line bg-canvas-elevated p-4 hover:border-accent hover:bg-canvas-hover", focusRing)}>
        <span className="flex min-w-0 items-baseline gap-2">
          <span className="truncate text-base font-semibold text-fg">{f.name}</span>
          {!f.named ? <NameBadge by={f.nameBy} /> : null}
        </span>
        {f.line ? <span className="line-clamp-2 text-sm text-fg-secondary">{f.line}</span> : null}
        <span title={t("features.card.flow_hint")} className="flex min-w-0 flex-wrap items-center gap-x-1 text-xs text-fg-secondary">
          <span className="sr-only">{t("features.card.flow")}</span>
          {file ? <span className="min-w-0 truncate text-fg-muted">{file}</span> : null}
          {line.map((p, i) => (
            <span key={i} className="flex min-w-0 items-center gap-1">
              {i > 0 || file ? <span aria-hidden="true" className="text-fg-muted">→</span> : null}
              <span className="truncate">{p}</span>
            </span>
          ))}
        </span>
        <span className="mt-auto flex min-w-0 flex-wrap gap-x-3 gap-y-1 pt-1 text-xs text-fg-muted">
          <span>{t("features.stat.changes", { days: windowDays(f.window) ?? 0, count: f.changes })}</span>
          {people.length > 0 ? <span title={t("features.card.people_hint")} className="min-w-0 truncate">{t("features.stat.people", { names: people.join("·") })}</span> : null}
          <span title={t("features.card.rules_hint")} className={(f.cards?.length ?? 0) > 0 ? "text-warning" : undefined}>{t("features.stat.rules", { count: f.cards?.length ?? 0 })}</span>
        </span>
      </AppLink>
      {edit}
    </li>
  );
}

/**
 * 기능 `/`(오른쪽 칸): 업무 묶음이 있으면 고른 묶음(`?g=`)의 기능을 일 순서대로, 없으면 기능 목록 하나.
 * 기능 = 서버 API 를 자원으로 묶은 것(internal/flow Features), 이름은 업무 말. 찾기는 맨 위 묻기 창(Workbench AskBar)이 한다.
 */
export function FeaturesPage() {
  const t = useT();
  const navigate = useNavigate();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const name = useNameFeatures(ws ?? "");
  const group = useGroupFeatures(ws ?? "");
  const list = useFeatures(ws, name.isPending || group.isPending);
  const [editing, setEditing] = useState(false);
  const readOnly = useReadOnly();
  const [shown, setShown] = useState(PAGE);
  useScreenWidth("full");
  const named = (list.data?.namedAt ?? "") !== "";
  const groups = list.data?.groups ?? [];
  // AI 가 꺼져 있으면(서버가 정한 지점의 sends) AI 동작은 머리에서 빼고 본문에 비활성 버튼 + 설정 링크로 둔다 — 머리 동작은 비활성을 그리지 못한다
  const aiOff = useAiPointOff(ws ?? "", AI_POINT.features, !readOnly);
  const ai = readOnly || !ws ? [] : [
    ...(named ? [] : [{ id: "name-features", label: name.isPending ? t("features.name.making") : t("features.name.make"),
      onSelect: () => { if (!name.isPending) { name.mutate(); } } }]),
    ...(groups.length > 0 ? [] : [{ id: "group-features", label: group.isPending ? t("features.groups.making") : t("features.groups.make"),
      onSelect: () => { if (!group.isPending) { group.mutate(); } } }]),
  ];
  // 기능 지도(묶음끼리·기능끼리 어떻게 이어지는지) — 묶음이 있으면 읽기 전용에서도 연다
  const mapAction = groups.length > 0 && ws ? [{ id: "feature-map", label: t("features.map.title"), onSelect: () => navigate("/map") }] : [];
  const actions = [
    ...mapAction,
    ...(readOnly || !ws ? [] : [
      ...(aiOff ? [] : ai),
      ...(groups.length > 0 ? [{ id: "edit-groups", label: editing ? t("features.groups.edit_done") : t("features.groups.edit"), onSelect: () => setEditing((x) => !x) }] : []),
    ]),
  ];
  usePageActions(actions.length > 0 ? actions : null);
  if (isLoading || list.isLoading) { return <ListSkeleton rows={6} />; }
  if (error) { return <ErrorState onRetry={refetch} description={describeError(error)} />; }
  if (list.error && !list.data) { return <ErrorState onRetry={() => void list.refetch()} description={describeError(list.error)} />; }
  const features = list.data?.features ?? [];
  return (
    <div className="flex flex-col gap-4">
      {aiOff && ai.length > 0 ? (
        <div className="flex flex-wrap items-center gap-2">
          {ai.map((a) => <Button key={a.id} size="sm" variant="secondary" disabled aria-describedby="features-ai-off">{a.label}</Button>)}
          <AiOffNote id="features-ai-off" />
        </div>
      ) : null}
      {name.error ? <p role="alert" className="text-sm text-danger">{t("features.name.failed", { error: describeError(name.error) })}</p> : null}
      {group.error ? <p role="alert" className="text-sm text-danger">{t("features.groups.failed", { error: describeError(group.error) })}</p> : null}
      {readOnly && __WITEMS__ && groups.length === 0 && features.length > 0 ? <ReadOnlyNote>{WITEMS_REASON.groups}</ReadOnlyNote> : null}
      {groups.length > 0 && ws ? (
        <GroupPane ws={ws} groups={groups} features={features} editing={editing}
          card={(f, edit) => <FeatureCard key={f.id} f={f} edit={edit} />} flowOf={(f) => flowLine(f, t)} />
      ) : features.length === 0 ? <p className="text-sm text-fg-muted">{t("features.none")}</p> : (
        <ul aria-label={t("features.title")} className="grid grid-cols-[repeat(auto-fill,minmax(16rem,1fr))] gap-3">
          {features.slice(0, shown).map((f) => <FeatureCard key={f.id} f={f} />)}
        </ul>
      )}
      {groups.length === 0 && features.length > shown ? (
        <div><Button variant="secondary" onClick={() => setShown((n) => n + PAGE)}>{t("features.more", { count: Math.min(PAGE, features.length - shown) })}</Button></div>
      ) : null}
    </div>
  );
}
