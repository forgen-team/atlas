import { useEffect, useId, useRef, useState } from "react";
import { InlineMessage, Select, TextField } from "@forgen-team/ui";
import { useBranches, usePRs } from "@/src/pages/code/impact/api";
import { useSources } from "@/src/shared/api/atlas";
import { describeError } from "@/src/shared/api/client";
import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { fitCols, useWidth } from "@/src/shared/lib/useWidth";

/** 브랜치 칸 하나의 최소 폭(설명 줄 「기본 브랜치 …」이 두 줄 넘게 꺾이지 않는 폭) */
const BRANCH_COL = 240;

/** 목록 한 줄 버튼 — 손가락 크기(44px) 이상, 긴 경로는 줄을 바꾼다. */
const ROW = cn("flex min-h-touch w-full min-w-0 flex-col items-start justify-center px-3 py-2 text-left hover:bg-canvas-hover", focusRing);

function ErrorLine({ error }: { error: unknown }) {
  return error ? <InlineMessage tone="danger">{describeError(error)}</InlineMessage> : null;
}

export interface BranchValue {
  source: string;
  base: string;
  head: string;
}

/**
 * 브랜치 비교: 저장소 고르기 → 바꾼 쪽(head) vs 기준(base). 커밋 sha 도 직접 적을 수 있다.
 * Witems 사본은 맥이 수집 때 알려 준 브랜치(폴더마다 최근 50개)를 고르게 한다(fromMac).
 */
export function BranchPicker({ ws, value, onChange, fromMac }: { ws: string; value: BranchValue; onChange: (next: BranchValue) => void; fromMac?: boolean }) {
  const list = useId();
  const sources = (useSources(ws).data ?? []).filter((s) => !s.kind || s.kind === "git");
  const branches = useBranches(ws, value.source);
  const def = branches.data?.default ?? "";
  const t = useT();
  // 바꾼 쪽·기준 칸을 옆으로 둘지는 이 칸의 실제 폭으로(창 폭이 아니라 — Witems 셸 안은 본문이 좁다)
  const [measure, width] = useWidth();
  // 저장소를 고르면 기준 칸을 그 저장소의 기본 브랜치로 채운다(지우면 비운 채로 두고 서버가 같은 기본 브랜치로 비교한다)
  const filled = useRef("");
  useEffect(() => {
    if (!def || filled.current === value.source) { return; }
    filled.current = value.source;
    if (!value.base) { onChange({ ...value, base: def }); }
  }, [def, value, onChange]);
  return (
    <div className="flex min-w-0 flex-col gap-3">
      <Select label={t("impact.input.repo")} placeholder={t("impact.input.choose")} value={value.source}
        onValueChange={(source) => onChange({ ...value, source, base: source === value.source ? value.base : "" })}
        options={sources.map((s) => ({ value: s.id, label: s.name }))} />
      <datalist id={list}>{(branches.data?.branches ?? []).map((b) => <option key={b} value={b} />)}</datalist>
      <div ref={measure} className={cn("grid min-w-0 gap-3", fitCols(width, BRANCH_COL, 12, 2) === 2 ? "grid-cols-2" : "grid-cols-1")}>
        <TextField label={t("impact.input.head")} className="min-w-0" value={value.head} placeholder="feature/x" onValueChange={({ value: head }) => onChange({ ...value, head })} inputProps={{ list }} />
        <TextField label={t("impact.input.base")} className="min-w-0" value={value.base} placeholder={def || "main"}
          description={!value.source || branches.isLoading ? undefined : def ? t("impact.input.base_default", { name: def }) : t("impact.input.base_no_default")}
          onValueChange={({ value: base }) => onChange({ ...value, base })} inputProps={{ list }} />
      </div>
      {fromMac && value.source && (branches.data?.branches ?? []).length > 0 ? <p className="text-xs text-fg-muted">{t("impact.input.branches_mac")}</p> : null}
      <ErrorLine error={branches.error} />
    </div>
  );
}

/** PR 고르기: 수집된 Bitbucket PR 을 제목·번호로 찾는다(Witems 사본도 수집한 PR 을 그대로 가진다). */
export function PRPicker({ ws, value, onChange }: { ws: string; value: { number: number; repo: string } | null; onChange: (pr: number, repo: string, title: string) => void }) {
  const [q, setQ] = useState("");
  const prs = usePRs(ws, q.trim());
  const list = prs.data ?? [];
  const t = useT();
  return (
    <div className="flex min-w-0 flex-col gap-2">
      <TextField label={t("impact.input.pr")} value={q} placeholder={t("impact.input.pr_placeholder")} onValueChange={({ value: next }) => setQ(next)} />
      <ErrorLine error={prs.error} />
      {list.length === 0 && !prs.isLoading && !prs.error ? <p className="text-sm text-fg-muted">{t("impact.input.no_prs")}</p> : null}
      {list.length > 0 ? (
        <ul aria-label={t("impact.input.prs")} className="max-h-64 overflow-y-auto border border-line divide-y divide-line-subtle">
          {list.map((p) => {
            const on = value?.number === p.number && value.repo === p.repo;
            return (
              <li key={`${p.repo}#${p.number}`}>
                <button type="button" aria-pressed={on} onClick={() => onChange(p.number, p.repo, p.title)} className={cn(ROW, on && "bg-canvas-subtle")}>
                  <span className="text-sm text-fg">#{p.number} {p.title}</span>
                  <span className="break-all text-xs text-fg-secondary">{p.repo} · {p.sourceBranch} → {p.destinationBranch} · {p.state}</span>
                </button>
              </li>
            );
          })}
        </ul>
      ) : null}
    </div>
  );
}
