/** Shapes and calls of the change log (PLANS.md "변경 기록" API 계약): GET /workspaces/{ws}/changes, /changes/weeks, /changes/{id}. */
import { useQuery } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";

export interface ChangeSummary {
  id: string;
  sourceId: string;
  repo: string;
  branch: string;
  /** start = 이 저장소의 첫 기록(비교할 이전 기록 없음) */
  kind: "change" | "start";
  prevCommit: string;
  commit: string;
  committedAt: string;
  recordedAt: string;
  commitCount: number;
  added: number;
  removed: number;
  changed: number;
  /** 같은 파일 묶음이 새 이름·id 로 바뀐 기능 수 */
  renamed: number;
  /** 라우트·표·칼럼·내보낸 이름이 없어지거나 이름이 바뀐 수 */
  breaking: number;
  affected: number;
  impactRunId: string;
  error: string;
  /** 이 범위(prevCommit..commit)에 새로 들어온 릴리즈 브랜치(release/*)·버전 태그, 최근 것 먼저(나머지는 moreReleases) */
  releases?: ChangeRelease[] | null;
  moreReleases?: number;
}

export interface ChangeRelease { name: string; kind: "branch" | "tag" }

/** 추가·삭제된 기능: 파일은 "저장소:경로" 앞 몇 개 */
export interface ChangeFeature {
  id: string;
  name: string;
  files?: string[] | null;
  /** 추가는 지금, 삭제는 이전 스냅샷 기준 구성 요소(화면·API 라우트·함수·표)와 그 코드 줄(나머지는 moreParts) — 상세에서만 */
  parts?: ChangePart[] | null;
  moreParts?: number;
  /** 삭제된 기능: 없어진 구성 요소를 쓰던 곳(아직 쓰는 곳 먼저, 나머지는 moreUsers) — 상세에서만 */
  users?: ChangeUser[] | null;
  moreUsers?: number;
}
export interface ChangePart { kind: "screen" | "route" | "function" | "table"; name: string; file: string; line?: number; text?: string }
/** 바뀐 줄: - 는 이전(old 줄 번호), + 는 지금(new 줄 번호). gap: 앞 줄과 이 줄 사이에 바뀌지 않은(또는 뺀) 줄이 있다 */
export interface ChangeLine { op: "-" | "+"; old?: number; new?: number; text: string; gap?: boolean }
/** 개선된 기능의 바뀐 함수·핸들러(심볼 밖 변경이면 파일) */
export interface ChangeSymbol { name: string; kind?: string; file: string; line?: number; endLine?: number; new?: boolean; lines: ChangeLine[] | null; more?: number }
/** 바뀐 심볼을 쓰는 바깥 곳: via = import · call_resolved · call_name_only · http · db · db_shared · submodule */
export interface ChangeReach { file: string; line?: number; symbol?: string; kind?: string; via: string; detail?: string; from: string; through?: string; depth: number }
export interface ChangedFeature extends ChangeFeature {
  files: string[] | null;
  symbols?: ChangeSymbol[] | null;
  moreSymbols?: number;
  reaches?: ChangeReach[] | null;
  moreReaches?: number;
}
export interface ChangeRenamed { id: string; name: string; prevId: string; prevName: string }
/** 깨지는 변경: file·line 은 이름이 바뀐 것·남은 표의 칼럼이면 지금 위치, 아니면 없어지기 전 위치 */
export interface ChangeBreak {
  kind: "route" | "table" | "column" | "export";
  change: "removed" | "renamed";
  name: string;
  to?: string;
  file: string;
  line?: number;
  /** 변경 전에 이걸 쓰던 곳(앞 몇 곳, 나머지는 moreUsers). still: 그중 변경 뒤에도 여전히 쓰는 곳 수 — 상세에서만 온다 */
  users?: ChangeUser[] | null;
  moreUsers?: number;
  still?: number;
  /** 쓰던 곳을 찾아봤다(두 스냅샷이 다 있었다). 라우트는 모든 저장소, 나머지는 바뀐 저장소 안에서 찾는다 */
  checked?: boolean;
  /** 변경 전 코드(- 줄, 이전 줄 번호. 나머지는 wasMore), 이름이 바뀐 것은 지금 코드(+ 줄) — 상세에서만 */
  was?: ChangeLine[] | null;
  wasMore?: number;
  is?: ChangeLine[] | null;
}
/** 깨지는 변경을 쓰던 곳: via = http · import · call_resolved · call_name_only · db. still: 변경 뒤에도 씀. text: line 의 코드(still 이면 지금, 아니면 이전) */
export interface ChangeUser { file: string; line?: number; symbol?: string; via: string; still?: boolean; text?: string }
export interface ChangeCommit { sha: string; subject: string; author: string; at: string }

export interface Change extends ChangeSummary {
  /** 커밋이 바꾼 파일 수(영향 분석 기준) */
  files?: number;
  commits: ChangeCommit[] | null;
  features: {
    added: ChangeFeature[] | null;
    removed: ChangeFeature[] | null;
    changed: ChangedFeature[] | null;
    renamed?: ChangeRenamed[] | null;
    breaking?: ChangeBreak[] | null;
    breaksMore?: number;
  } | null;
}

/** 한 주(월~일, 커밋 시각): 기능은 그 주에 몇 번 바뀌어도 한 번 센다 */
export interface ChangeWeek {
  start: string;
  end: string;
  changes: number;
  commits: number;
  added: number;
  removed: number;
  changed: number;
  renamed: number;
  breaking: number;
  highlights: { added: string[] | null; removed: string[] | null; changed: string[] | null; renamed: ChangeRenamed[] | null; breaking: ChangeBreak[] | null };
  items: ChangeSummary[] | null;
}

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/changes`;

export const changeKeys = {
  list: (ws: string) => ["workspaces", ws, "changes"] as const,
  detail: (ws: string, id: string) => ["workspaces", ws, "changes", id] as const,
  weeks: (ws: string, repo: string) => ["workspaces", ws, "changes", "weeks", repo] as const,
};

export const changeHref = (id: string) => `/changes/${encodeURIComponent(id)}`;

/** 최근 것 먼저(서버가 200개까지). */
export function useChanges(ws: string | null) {
  return useQuery({
    queryKey: changeKeys.list(ws ?? ""),
    queryFn: async () => (await apiFetch<{ items: ChangeSummary[] | null }>(base(ws ?? ""))).items ?? [],
    enabled: Boolean(ws),
  });
}

/** 주별 묶음(최근 주 먼저) — repo 를 주면 그 저장소만. repos 는 모든 기록의 저장소. */
export function useChangeWeeks(ws: string | null, repo: string) {
  return useQuery({
    queryKey: changeKeys.weeks(ws ?? "", repo),
    queryFn: async () => {
      const q = repo ? `?repo=${encodeURIComponent(repo)}` : "";
      const r = await apiFetch<{ weeks: ChangeWeek[] | null; repos: string[] | null }>(`${base(ws ?? "")}/weeks${q}`);
      return { weeks: r.weeks ?? [], repos: r.repos ?? [] };
    },
    enabled: Boolean(ws),
    placeholderData: (prev) => prev,
  });
}

export function useChange(ws: string | null, id: string) {
  return useQuery({
    queryKey: changeKeys.detail(ws ?? "", id),
    queryFn: () => apiFetch<Change>(`${base(ws ?? "")}/${encodeURIComponent(id)}`),
    enabled: Boolean(ws && id),
  });
}
