import { useState } from "react";
import { Checkbox, Select, TextField } from "@forgen-team/ui";
import { useT } from "@/src/shared/i18n";
import type { Inventory } from "./collect-plan-api";
import { baseBranchOptions, orderRepos } from "./collect-plan-form";

/**
 * 맥이 보고한 저장소 체크 목록(W, 재설계 §3-6): 검색 + 고른 것 먼저. 고른 것 중 맥 목록에 없는 경로도 남아 보인다.
 * bases 를 주면 고른 저장소 줄마다 기준 브랜치(변경 기록을 쌓는 브랜치, 2026-12-17)를 고른다 — 저장은 [구성 저장].
 */
export function RepoPicker({ inventory, repos, setRepos, bases, setBase }: {
  inventory: Inventory | null; repos: string[]; setRepos: (repos: string[]) => void;
  bases?: Record<string, string>; setBase?: (path: string, branch: string) => void;
}) {
  const t = useT();
  const [query, setQuery] = useState("");
  const chosen = new Set(repos);
  const rows = orderRepos(inventory?.repos ?? [], inventory?.roots ?? [], repos, query);
  const byPath = new Map((inventory?.repos ?? []).map((r) => [r.path, r]));
  const toggle = (path: string, on: boolean) => {
    const next = new Set(chosen);
    if (on) { next.add(path); } else { next.delete(path); }
    setRepos([...next]);
  };
  return (
    <div className="flex flex-col gap-2">
      <TextField placeholder={t("settings.collect.find_repos")} value={query} onValueChange={({ value }) => setQuery(value)} inputProps={{ "aria-label": t("settings.collect.find_repos"), type: "search" }} />
      {rows.length === 0 ? <p className="py-2 text-sm text-fg-muted">{query ? t("settings.collect.no_match") : t("settings.collect.no_inventory")}</p> : (
        <ul aria-label={t("settings.collect.repo_list")} className="flex max-h-[28rem] flex-col divide-y divide-line-subtle overflow-y-auto">
          {rows.map((r) => {
            const base = bases?.[r.path] ?? "";
            return (
              <li key={r.path} title={r.path} className="flex flex-col gap-2 py-2">
                <div className="flex items-center gap-3">
                  <Checkbox checked={chosen.has(r.path)} onCheckedChange={(on) => toggle(r.path, on)} label={r.name} />
                  <span className="ml-auto min-w-0 truncate text-xs text-fg-muted">{r.meta}</span>
                </div>
                {setBase && chosen.has(r.path) ? (
                  <Select className="max-w-xs pl-8" label={<span className="sr-only">{t("settings.collect.base_branch_of", { name: r.name })}</span>} value={base} onValueChange={(v) => setBase(r.path, v)}
                    options={[{ value: "", label: t("settings.collect.base_branch_current") }, ...baseBranchOptions(byPath.get(r.path), base).map((b) => ({ value: b, label: b }))]} />
                ) : null}
              </li>
            );
          })}
        </ul>
      )}
    </div>
  );
}
