import { t as defaultT, type MessageKey, type Params } from "@/src/shared/i18n";
import { formatTime } from "@/src/shared/lib/format";
import type { ChangeSummary } from "./api";

type Translate = (key: MessageKey, params?: Params) => string;

export const shortSha = (sha: string) => sha.slice(0, 7);

/** 목록 행 제목·화면 제목: "저장소 · 브랜치 짧은커밋" */
export function changeTitle(c: Pick<ChangeSummary, "repo" | "branch" | "commit">): string {
  return `${[c.repo, c.branch].filter(Boolean).join(" · ")} ${shortSha(c.commit)}`.trim();
}

/** 목록 행 보조 줄: 커밋 n · 기능 추가 n · 기능 삭제 n · 바뀐 기능 n · 영향 받는 기능 n · 시각 (0인 추가·삭제는 뺀다). 첫 기록(start)은 "기준 시작…" · 시각. */
export function changeMeta(c: ChangeSummary, t: Translate = defaultT): string {
  const time = formatTime(c.committedAt || c.recordedAt);
  const parts = c.kind === "start" ? [t("changes.meta.start")] : [
    t("changes.meta.commits", { count: c.commitCount }),
    c.added > 0 ? t("changes.meta.added", { count: c.added }) : "",
    c.removed > 0 ? t("changes.meta.removed", { count: c.removed }) : "",
    t("changes.meta.changed", { count: c.changed }),
    t("changes.meta.affected", { count: c.affected }),
  ];
  return [...parts, time].filter(Boolean).join(" · ");
}

/** 경로의 파일 이름만 */
export const fileName = (path: string) => path.slice(path.lastIndexOf("/") + 1) || path;
