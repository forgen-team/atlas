import { useEffect, useLayoutEffect, useState, type ReactNode } from "react";
import { useSearchParams } from "react-router-dom";
import { Button } from "@wooo-jin/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { useMoveFeature, useRenameGroup, type Feature, type FeatureGroup } from "./api";

/** 묶음 목록을 왼쪽 칸으로 둘 최소 폭 — 이보다 좁으면(셸 왼쪽 메뉴 옆 좁은 폭) 위쪽 줄로 올려 내용 칸 폭을 지킨다. */
export const GROUPS_SIDE_MIN = 880;

/** 요소 폭(ResizeObserver, 콜백 ref — 그리는 요소가 바뀌어도 따라간다). 없는 환경(jsdom)은 넓은 것으로 본다. */
export function useWidth(): [(el: HTMLDivElement | null) => void, number] {
  const [el, setEl] = useState<HTMLDivElement | null>(null);
  const [width, setWidth] = useState(Number.POSITIVE_INFINITY);
  useLayoutEffect(() => {
    if (!el || typeof ResizeObserver === "undefined") { return; }
    setWidth(el.getBoundingClientRect().width);
    const ro = new ResizeObserver(([e]) => { if (e) { setWidth(e.contentRect.width); } });
    ro.observe(el);
    return () => ro.disconnect();
  }, [el]);
  return [setEl, width];
}

/** 기능 목록에서 고른 묶음(`?g=`) — 주소에 남아 뒤로 가기로 돌아온다. 없거나 모르는 id 면 첫 묶음. */
export function useShownGroup(groups: FeatureGroup[]): FeatureGroup | undefined {
  const [params] = useSearchParams();
  const g = params.get("g");
  return groups.find((x) => x.id === g) ?? groups[0];
}

/** 기능이 든 묶음 */
export function groupOf(groups: FeatureGroup[], feature: string): FeatureGroup | undefined {
  return groups.find((g) => g.steps.some((s) => s.id === feature) || g.other.includes(feature));
}

export function groupHref(id: string): string {
  return `/?g=${encodeURIComponent(id)}`;
}

function countOf(g: FeatureGroup): number {
  return g.steps.length + g.other.length;
}

/** 묶음 목록: 넓으면 왼쪽 칸(본문 안 카드 — 셸 메뉴와 다른 모양), 좁으면 위쪽 줄. shown 이 없으면(답 화면) 고른 표시 없이. */
export function GroupList({ groups, shown, side }: { groups: FeatureGroup[]; shown?: string; side: boolean }) {
  const t = useT();
  return (
    <nav aria-label={t("features.groups.title")}
      className={side ? "sticky top-4 self-start border border-line bg-canvas-elevated" : "min-w-0"}>
      {side ? <h2 className="border-b border-line px-3 py-2 text-xs font-semibold text-fg-secondary">{t("features.groups.title")}</h2> : null}
      <ul className={side ? "flex flex-col py-1" : "flex flex-wrap gap-2"}>
        {groups.map((g) => {
          const on = g.id === shown;
          return (
            <li key={g.id} className="min-w-0">
              <AppLink to={groupHref(g.id)} aria-current={on ? "page" : undefined}
                className={cn(side
                  ? cn("flex min-w-0 items-baseline justify-between gap-2 border-l-2 px-3 py-2 text-sm", on ? "border-accent bg-canvas-hover font-semibold text-fg" : "border-transparent text-fg-secondary hover:bg-canvas-hover hover:text-fg")
                  : cn("flex items-baseline gap-2 border px-3 py-1 text-sm", on ? "border-accent bg-canvas-hover font-semibold text-fg" : "border-line text-fg-secondary hover:border-accent hover:text-fg"),
                focusRing)}>
                <span className="truncate">{g.name}</span>
                <span className="shrink-0 text-xs tabular-nums text-fg-muted">{countOf(g)}</span>
              </AppLink>
            </li>
          );
        })}
      </ul>
    </nav>
  );
}

function GroupName({ ws, g, editing }: { ws: string; g: FeatureGroup; editing: boolean }) {
  const t = useT();
  const rename = useRenameGroup(ws);
  const [name, setName] = useState(g.name);
  useEffect(() => { setName(g.name); }, [g.name]);
  if (!editing) { return <h2 className="text-xl font-semibold text-fg">{g.name}</h2>; }
  return (
    <form className="flex flex-wrap items-center gap-2" onSubmit={(e) => { e.preventDefault(); rename.mutate({ group: g.id, name }); }}>
      <input value={name} onChange={(e) => setName(e.target.value)} aria-label={t("features.groups.rename")} maxLength={24}
        className={cn("h-9 w-64 max-w-full border border-line bg-canvas px-3 text-base font-semibold text-fg", focusRing)} />
      <Button type="submit" variant="secondary" disabled={rename.isPending || name.trim() === g.name}>{t("features.groups.save")}</Button>
      {rename.error ? <span role="alert" className="text-sm text-danger">{describeError(rename.error)}</span> : null}
    </form>
  );
}

function MoveTo({ ws, f, groups, at }: { ws: string; f: Feature; groups: FeatureGroup[]; at: string }) {
  const t = useT();
  const move = useMoveFeature(ws);
  return (
    <select value={at} disabled={move.isPending} aria-label={t("features.groups.move", { name: f.name })}
      onChange={(e) => move.mutate({ feature: f.id, group: e.target.value })}
      className={cn("h-8 max-w-full border border-line bg-canvas px-2 text-sm text-fg", focusRing)}>
      {groups.map((g) => <option key={g.id} value={g.id}>{g.name}</option>)}
    </select>
  );
}

/** 일 순서의 한 단계: 번호(코드 호출로 순서가 확인된 것만) · 기능(누르면 기능 페이지) · 한 줄 흐름. */
function StepRow({ n, f, why, flow, edit }: { n?: number; f: Feature; why?: string; flow: string[]; edit: ReactNode }) {
  return (
    <li className="flex min-w-0 gap-3">
      <span aria-hidden="true" className={cn("mt-3 flex h-6 w-6 shrink-0 items-center justify-center text-xs tabular-nums",
        n ? "border border-accent text-accent" : "text-fg-muted")}>{n ?? "·"}</span>
      <div className="flex min-w-0 flex-1 flex-col gap-2 border border-line bg-canvas-elevated p-3">
        <AppLink to={`/features/${encodeURIComponent(f.id)}`} title={why}
          className={cn("flex min-w-0 flex-col gap-1 hover:text-accent", focusRing)}>
          <span className="flex min-w-0 flex-wrap items-baseline gap-x-2">
            <span className="truncate text-base font-semibold text-fg">{f.name}</span>
          </span>
          {f.line ? <span className="line-clamp-2 text-sm text-fg-secondary">{f.line}</span> : null}
          {flow.length > 0 ? <span className="truncate text-xs text-fg-muted">{flow.join(" → ")}</span> : null}
        </AppLink>
        {edit}
      </div>
    </li>
  );
}

/**
 * 고른 업무 묶음의 기능: 일 순서대로, 순서를 모르는 기능은 맨 뒤 '그 밖의 기능'.
 * card 는 '그 밖의 기능' 칸에 쓰는 기능 카드(FeaturesPage FeatureCard), flowOf 는 한 줄 흐름.
 */
export function GroupPane({ ws, groups, features, editing, card, flowOf }: {
  ws: string; groups: FeatureGroup[]; features: Feature[]; editing: boolean;
  card: (f: Feature, edit: ReactNode) => ReactNode; flowOf: (f: Feature) => string[];
}) {
  const t = useT();
  const g = useShownGroup(groups);
  if (!g) { return null; }
  const byID = new Map(features.map((f) => [f.id, f]));
  const edit = (f: Feature) => (editing ? <MoveTo ws={ws} f={f} groups={groups} at={g.id} /> : null);
  // 순서가 코드로 확인된 단계만 번호를 달고 앞에, 나머지는 번호 없이 그 뒤에
  const found = g.steps.flatMap((s) => { const f = byID.get(s.id); return f ? [{ s, f }] : []; });
  const steps = [...found.filter(({ s }) => !s.weak), ...found.filter(({ s }) => s.weak)];
  const other = g.other.flatMap((id) => { const f = byID.get(id); return f ? [f] : []; });
  return (
    <section aria-labelledby="feature-group-name" className="flex min-w-0 flex-col gap-4">
      <div id="feature-group-name" className="flex min-w-0 flex-col gap-1">
        <GroupName ws={ws} g={g} editing={editing} />
        {g.line ? <p className="text-sm text-fg-secondary">{g.line}</p> : null}
      </div>
      {steps.length > 0 ? (
        <ol aria-label={t("features.groups.order")} className="flex flex-col gap-2">
          {steps.map(({ s, f }, i) => {
            const after = s.after ? byID.get(s.after)?.name : undefined;
            const why = after && s.table ? t("features.groups.after", { name: after, table: s.table }) : undefined;
            return <StepRow key={f.id} n={s.weak ? undefined : i + 1} f={f} why={why} flow={flowOf(f)} edit={edit(f)} />;
          })}
        </ol>
      ) : null}
      {other.length > 0 ? (
        <div className="flex min-w-0 flex-col gap-2">
          {steps.length > 0 ? <h3 className="text-sm font-semibold text-fg-secondary">{t("features.groups.other")}</h3> : null}
          <ul aria-label={steps.length > 0 ? t("features.groups.other") : g.name} className="grid grid-cols-[repeat(auto-fill,minmax(16rem,1fr))] gap-3">
            {other.map((f) => card(f, edit(f)))}
          </ul>
        </div>
      ) : null}
    </section>
  );
}
