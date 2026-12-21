import { useState } from "react";
import { Button, EmptyState, ErrorState, List, ListRow, ListSkeleton, Select } from "@wooo-jin/ui";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { usePageActions } from "@/src/shared/lib/screen-chrome";
import { useCurrentWorkspace } from "@/src/shared/lib/workspace";
import { SetupEmpty } from "@/src/shared/ui/SetupEmpty";
import { changeHref, useChanges } from "./api";
import { changeMeta, changeTitle } from "./format";

/**
 * 변경 기록 `/changes`(2026-12-17 오너: 기준 브랜치에 변경이 있을 때마다 기록): 최근 것 먼저 한 줄씩 — 제목은 저장소 · 브랜치 짧은커밋,
 * 보조 줄은 기능 추가·삭제·바뀜·영향·커밋 수와 시각. 저장소가 둘 이상이면 위에 저장소 고르기.
 */
export function ChangesPage() {
  const t = useT();
  const { workspace, isLoading, error, refetch } = useCurrentWorkspace();
  const ws = workspace?.id ?? null;
  const q = useChanges(ws);
  const [repo, setRepo] = useState("");
  usePageActions(null);
  if (isLoading || q.isLoading) { return <ListSkeleton rows={6} />; }
  const failed = error ?? (q.data ? null : q.error);
  if (failed) { return <ErrorState onRetry={() => { void refetch(); void q.refetch(); }} description={describeError(failed)} />; }
  if (!workspace) { return <SetupEmpty to="/settings/collect" />; }
  const items = q.data ?? [];
  if (items.length === 0) {
    return (
      <EmptyState
        title={t("changes.empty.title")}
        description={t("changes.empty.description")}
        action={<Button asChild variant="secondary"><AppLink to="/settings/collect">{t("changes.empty.action")}</AppLink></Button>}
      />
    );
  }
  const repos = [...new Set(items.map((c) => c.repo))].sort((a, b) => a.localeCompare(b));
  const picked = repos.includes(repo) ? repo : "";
  const shown = picked ? items.filter((c) => c.repo === picked) : items;
  const title = t("changes.list.title");
  return (
    <div className="flex min-w-0 flex-col gap-4">
      {repos.length > 1 ? (
        <div className="max-w-sm">
          <Select label={t("changes.filter.repo")} value={picked} onValueChange={setRepo}
            options={[{ value: "", label: t("changes.filter.all") }, ...repos.map((r) => ({ value: r, label: r }))]} />
        </div>
      ) : null}
      <List aria-label={title}>
        {shown.map((c) => (
          <ListRow key={c.id} title={changeTitle(c)} href={changeHref(c.id)} metaLines={2} meta={changeMeta(c, t)} tone={c.error ? "danger" : undefined} />
        ))}
      </List>
    </div>
  );
}
