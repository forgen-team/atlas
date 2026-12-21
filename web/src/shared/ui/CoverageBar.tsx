import { useT } from "@/src/shared/i18n";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { Fold } from "./Fold";

/** 답이 본 코드(internal/coverage): 저장소별 커밋·커밋 날짜·origin 확인 시각(오래된 확인 먼저)과 어디서도 못 본 서브모듈. 응답할 때 서버가 계산한다. */
export interface Coverage {
  repos: Array<{ name: string; commit: string; committedAt?: string; syncedAt?: string }>;
  unseen: Array<{ repo: string; path: string; name: string }> | null;
  oldest?: string;
  /** origin 과 맞춘 적이 없는(확인 시각 없음) 저장소가 있거나, 가장 오래 전에 맞춘 것이 7일(서버 StaleAfter)을 넘었다 */
  stale: boolean;
}

/** 커밋 날짜: 커미터 시간대의 날짜 그대로(YYYY-MM-DD). */
const day = (iso?: string) => (iso ? iso.slice(0, 10) : "");

/** 확인 시각(UTC): 보는 사람 시간대의 날짜(YYYY-MM-DD). */
const localDay = (iso: string) => {
  const d = new Date(iso);
  if (Number.isNaN(d.getTime())) { return day(iso); }
  return `${d.getFullYear()}-${String(d.getMonth() + 1).padStart(2, "0")}-${String(d.getDate()).padStart(2, "0")}`;
};

/** 줄에 이름을 다 늘어놓지 않는다: 앞의 몇 개만, 나머지는 개수. */
const shownNames = 3;

/**
 * 답 맨 위 접는 줄: "색인 안 된 서브모듈: <이름> · 본 코드: <가장 오래된 저장소> <날짜> 외 n개". 오래됐으면 경고 색과 '오래됨'.
 * 누르면 저장소별 커밋·날짜와 색인 안 된 서브모듈 목록이 펼쳐진다.
 */
export function CoverageBar({ coverage }: { coverage: Coverage | null | undefined }) {
  const t = useT();
  const repos = coverage?.repos ?? [];
  if (!coverage || repos.length === 0) { return null; }
  const unseen = coverage.unseen ?? [];
  const head = repos[0];
  const seen = (head.syncedAt
    ? t("common.coverage.seen", { repo: head.name, at: localDay(head.syncedAt) })
    : t("common.coverage.seen_unsynced", { repo: head.name, at: day(head.committedAt) || `@${head.commit}` }))
    + (repos.length > 1 ? ` ${t("common.coverage.more", { count: repos.length - 1 })}` : "");
  const names = unseen.slice(0, shownNames).map((s) => s.name).join(", ")
    + (unseen.length > shownNames ? ` ${t("common.coverage.more", { count: unseen.length - shownNames })}` : "");
  const missing = unseen.length > 0 ? t("common.coverage.unseen", { names }) : "";
  return (
    <Fold title={missing ? `${missing} · ${seen}` : seen} label={t("common.coverage.label")}
      tone={coverage.stale ? "warning" : undefined} badge={coverage.stale ? t("common.coverage.stale") : undefined}>
      <CoverageDetail coverage={coverage} />
    </Fold>
  );
}

/** 저장소별 커밋·날짜와 색인 안 된 서브모듈 목록(접는 줄·머리 칩이 펼치는 내용). */
export function CoverageDetail({ coverage }: { coverage: Coverage }) {
  const t = useT();
  const repos = coverage.repos ?? [];
  const unseen = coverage.unseen ?? [];
  return (
    <div className="flex min-w-0 flex-col gap-2">
      {unseen.length > 0 ? (
        <ul aria-label={t("common.coverage.unseen_list")} className="flex min-w-0 flex-col gap-1 text-xs text-fg">
          {unseen.map((s) => (
            <li key={`${s.repo}:${s.path}`} className="flex min-w-0 flex-wrap gap-x-2">
              <span className="break-all">{s.name}</span>
              <span className="break-all text-fg-secondary">{s.repo}/{s.path}</span>
            </li>
          ))}
        </ul>
      ) : null}
      <ul aria-label={t("common.coverage.repos")} className="flex min-w-0 flex-col gap-1 text-xs text-fg">
        {repos.map((r) => (
          <li key={r.name} className="flex min-w-0 flex-wrap gap-x-2">
            <span className="break-all">{r.name}</span>
            <span className="font-mono text-fg-secondary">@{r.commit}</span>
            {r.committedAt ? <span className="tabular-nums text-fg-secondary">{day(r.committedAt)}</span> : null}
          </li>
        ))}
      </ul>
    </div>
  );
}

/**
 * 머리줄 오른쪽 칩: "코드 기준 <가장 오래된 확인 날짜> · 저장소 n개"(색인 안 된 서브모듈이 있으면 그 수까지), 오래됐으면 옆에 경고 칩.
 * 누르면 onToggle — 펼친 목록(CoverageDetail)은 부르는 쪽이 머리 아래에 둔다.
 */
export function CoverageChip({ coverage, open, onToggle }: { coverage: Coverage | null | undefined; open: boolean; onToggle: () => void }) {
  const t = useT();
  const repos = coverage?.repos ?? [];
  if (!coverage || repos.length === 0) { return null; }
  const head = repos[0];
  const at = head.syncedAt ? localDay(head.syncedAt) : day(head.committedAt) || `@${head.commit}`;
  const unseen = (coverage.unseen ?? []).length;
  return (
    <button type="button" aria-expanded={open} aria-label={t("common.coverage.label")} onClick={onToggle}
      className={cn("flex min-h-touch shrink-0 items-center gap-2 text-xs", focusRing)}>
      <span className={cn("border px-2 py-1", open ? "border-fg-secondary text-fg" : "border-line text-fg-secondary hover:bg-canvas-hover")}>
        {t("common.coverage.chip", { at: /^\d{4}-\d\d-\d\d$/.test(at) ? `${at.slice(5, 7)}/${at.slice(8)}` : at, count: repos.length })}
        {unseen > 0 ? ` · ${t("common.coverage.chip_unseen", { count: unseen })}` : ""}
      </span>
      {coverage.stale ? <span className="border border-warning px-2 py-1 text-warning">{t("common.coverage.chip_stale")}</span> : null}
    </button>
  );
}
