import { useState } from "react";
import { Button, EmptyState, ErrorState, List, ListRow, ListSkeleton, Section, Select } from "@wooo-jin/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { changeHref, useChangeWeeks, type ChangeWeek } from "./api";
import { changeMeta, changeTitle, weekLineText, weekLines, weekRange } from "./format";

/** 한 주: 머리(기간) · 분류 줄(깨지는 변경·추가·삭제·이름 변경·개선 — 수와 앞 몇 개 이름) · 그 주의 기록 행. */
function WeekGroup({ week }: { week: ChangeWeek }) {
  const t = useT();
  const range = weekRange(week, t);
  const lines = weekLines(week, t);
  return (
    <Section title={range} description={lines.length === 0 ? t("changes.week.none") : undefined} aria-label={range}>
      <div className="flex min-w-0 flex-col gap-3">
        {lines.length > 0 ? (
          <ul className="flex min-w-0 flex-col gap-1 text-sm text-fg-secondary">
            {lines.map((l) => (
              <li key={l.label} className="min-w-0 break-words">
                {l.items.length === 0 ? weekLineText(l, t) : (
                  <>
                    {t("changes.week.line", { label: l.label, count: l.count })}{": "}
                    {l.items.map((i, k) => <span key={k} title={i.title}>{k > 0 ? ", " : ""}{i.text}</span>)}
                    {l.rest > 0 ? ` ${t("changes.week.rest", { count: l.rest })}` : null}
                  </>
                )}
              </li>
            ))}
          </ul>
        ) : null}
        <List aria-label={range}>
          {(week.items ?? []).map((c) => (
            <ListRow key={c.id} title={changeTitle(c)} href={changeHref(c.id)} metaLines={2} meta={changeMeta(c, t)} tone={c.error ? "danger" : undefined} />
          ))}
        </List>
      </div>
    </Section>
  );
}

/**
 * 변경 기록 `/changes`(2026-12-17 오너: 기준 브랜치에 변경이 있을 때마다 기록): 주(월~일)마다 묶어 최근 주 먼저 —
 * 주 머리에 깨지는 변경·추가·삭제·이름 변경·개선의 수와 앞 몇 개 이름, 그 아래 기록 행(저장소 · 브랜치 짧은커밋).
 * 저장소가 둘 이상이면 위에 저장소 고르기(고르면 요약도 그 저장소만).
 */
export function ChangesPage() {
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const [repo, setRepo] = useState("");
  const q = useChangeWeeks(ws, repo);
  usePageActions(null);
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  const failed = error ?? (q.data ? null : q.error);
  if (failed) { return <ErrorState onRetry={() => { void refetch(); void q.refetch(); }} description={describeError(failed)} />; }
  if (!workspace) { return <SetupEmpty to="/settings/collect" />; }
  const repos = q.data?.repos ?? [];
  const weeks = q.data?.weeks ?? [];
  if (repos.length === 0) {
    return (
      <EmptyState
        title={t("changes.empty.title")}
        description={t("changes.empty.description")}
        action={<Button asChild variant="secondary"><AppLink to="/settings/collect">{t("changes.empty.action")}</AppLink></Button>}
      />
    );
  }
  const picked = repos.includes(repo) ? repo : "";
  return (
    <div className="flex min-w-0 flex-col gap-6">
      {repos.length > 1 ? (
        <div className="max-w-sm">
          <Select label={t("changes.filter.repo")} value={picked} onValueChange={setRepo}
            options={[{ value: "", label: t("changes.filter.all") }, ...repos.map((r) => ({ value: r, label: r }))]} />
        </div>
      ) : null}
      {weeks.map((w) => <WeekGroup key={w.start} week={w} />)}
    </div>
  );
}
