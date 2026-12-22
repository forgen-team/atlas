/** Shapes and calls of the change log: GET /workspaces/{ws}/changes, /changes/weeks, /changes/weeks/{start}(주 노트), /changes/{id}. */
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
  /** 깨지는 변경 중 아직 쓰는 곳이 있는 것(고쳐야 함) · 쓰는 곳을 찾아본 것 — judged 일 때만(수집 때 판정) */
  breakingFix?: number;
  breakingChecked?: number;
  judged?: boolean;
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

/** 한 주(월~일, 커밋 시각): 기능은 그 주에 몇 번 바뀌어도 한 번 센다. missed·unchecked 는 주 노트와 같은 판정(지금 최신 코드 기준) */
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
  /** 계약이 바뀌었는데 아직 옛것을 쓰는 곳이 있는 것 수 · 쓰던 곳을 확인 못 한 것 수 */
  missed?: number;
  unchecked?: number;
  highlights: { added: string[] | null; removed: string[] | null; changed: string[] | null; renamed: ChangeRenamed[] | null; breaking: ChangeBreak[] | null };
  /** 그 주의 기록들 — 예전 주소(?c=<id>, /changes/:id)를 그 주로 보내는 데 쓴다 */
  items: ChangeSummary[] | null;
}

/** 주 노트의 저장소 한 줄: 그 주에 바뀐 범위(from..to) · 커밋 수 · 새 릴리즈 */
export interface NoteRepo { repo: string; branch: string; commits: number; from: string; to: string; releases: ChangeRelease[] | null; moreReleases: number }
/** 주 노트의 계약 변경(기존 깨지는 변경 + 어느 기록에서 왔는지). key = "break:" + repo + ":" + kind + ":" + name */
export interface NoteBreak extends ChangeBreak { key: string; repo: string; changeId: string; commit: string; committedAt: string }
/** 기능 하나의 저장소별 변경(기존 기능 항목의 같은 필드) */
export interface NoteFeaturePart {
  repo: string;
  changeId: string;
  commit: string;
  files: string[] | null;
  symbols?: ChangeSymbol[] | null;
  moreSymbols?: number;
  reaches?: ChangeReach[] | null;
  moreReaches?: number;
  parts?: ChangePart[] | null;
  moreParts?: number;
  users?: ChangeUser[] | null;
  moreUsers?: number;
}
/** 기능 하나(전체로 봄: 같은 기능의 저장소 여럿이 한 항목). key = "feature:" + id */
export interface NoteFeature { key: string; id: string; name: string; repos: NoteFeaturePart[] | null }
export interface NoteRenamed extends ChangeRenamed { repo: string }
/** 근거 위치: file 은 "저장소:경로" */
/** quote: 서술을 쓸 때 본 코드 원문(번호 붙은 줄), role: 그 코드가 무엇인가(지금 코드·바뀌기 전 코드·쓰던 곳) */
export interface StoryRef { file: string; line: number; endLine?: number; quote?: string; role?: string }
export interface StoryLine { text: string; refs: StoryRef[] | null }
/** title: 사용자·운영 관점에서 무엇이 왜 바뀌었나 한 문장 */
/** same: 바뀌기 전/뒤/할 일이 앞 항목과 같아 제목만 둔 항목 — 그 항목의 키와 화면 이름(sameName) */
export interface StoryItem { title?: string; now?: string; then?: string; todo?: string; refs: StoryRef[] | null; same?: string; sameName?: string }
/** LLM 서술(근거 없는 문장은 서버가 버린다). stale: 지금 사실과 다른 이전 수집 기준으로 쓴 것 */
/** waiting: 아직 서술하지 못해 다음 수집으로 넘긴 항목 키 */
export interface Story { builtAt: string; model: string; stale: boolean; summary: StoryLine[] | null; items: Record<string, StoryItem> | null; waiting?: string[] | null }

/** 한 주의 릴리즈 노트: 신경 쓸 곳(놓친 곳) 먼저, 그다음 기능 추가·변경·삭제, 함께 고쳐진 계약 변경, 저장소 */
export interface WeekNote {
  start: string;
  end: string;
  /** 판정에 쓴 가장 최근 스냅샷 시각 */
  judgedAt: string;
  commits: number;
  repos: NoteRepo[] | null;
  missed: NoteBreak[] | null;
  unchecked: NoteBreak[] | null;
  added: NoteFeature[] | null;
  changed: NoteFeature[] | null;
  removed: NoteFeature[] | null;
  renamed: NoteRenamed[] | null;
  settled: NoteBreak[] | null;
  story?: Story | null;
  /** 주가 아직 끝나지 않음 — 서술은 주가 끝난 뒤(월요일 수집) 한 번 쓴다 */
  ongoing?: boolean;
}

const base = (ws: string) => `/workspaces/${encodeURIComponent(ws)}/changes`;

export const changeKeys = {
  list: (ws: string) => ["workspaces", ws, "changes"] as const,
  detail: (ws: string, id: string) => ["workspaces", ws, "changes", id] as const,
  weeks: (ws: string) => ["workspaces", ws, "changes", "weeks"] as const,
  note: (ws: string, start: string) => ["workspaces", ws, "changes", "week-note", start] as const,
};

/** 기록 하나의 주소(기능 지도가 쓴다): 변경 기록 화면이 그 기록이 든 주(?w=)로 보낸다. */
export const changeHref = (id: string) => `/changes?c=${encodeURIComponent(id)}`;

/** 주 하나: 쿼리(?w=월요일) — 목록 옆에서 고른 것이라 같은 화면이다(셸이 하위 주소로 보고 ← 를 그리지 않게). */
export const weekHref = (start: string) => `/changes?w=${encodeURIComponent(start)}`;

/** 최근 것 먼저(서버가 200개까지). */
export function useChanges(ws: string | null) {
  return useQuery({
    queryKey: changeKeys.list(ws ?? ""),
    queryFn: async () => (await apiFetch<{ items: ChangeSummary[] | null }>(base(ws ?? ""))).items ?? [],
    enabled: Boolean(ws),
  });
}

/** 주별 묶음(최근 주 먼저, 저장소 구분 없음). repos 는 모든 기록의 저장소. */
export function useChangeWeeks(ws: string | null) {
  return useQuery({
    queryKey: changeKeys.weeks(ws ?? ""),
    queryFn: async () => {
      const r = await apiFetch<{ weeks: ChangeWeek[] | null; repos: string[] | null }>(`${base(ws ?? "")}/weeks`);
      return { weeks: r.weeks ?? [], repos: r.repos ?? [] };
    },
    enabled: Boolean(ws),
  });
}

/** 한 주의 노트(start = 그 주 월요일 YYYY-MM-DD). 없는 주는 404. */
export function useChangeWeekNote(ws: string | null, start: string) {
  return useQuery({
    queryKey: changeKeys.note(ws ?? "", start),
    queryFn: () => apiFetch<WeekNote>(`${base(ws ?? "")}/weeks/${encodeURIComponent(start)}`),
    enabled: Boolean(ws && start),
  });
}

export function useChange(ws: string | null, id: string) {
  return useQuery({
    queryKey: changeKeys.detail(ws ?? "", id),
    queryFn: () => apiFetch<Change>(`${base(ws ?? "")}/${encodeURIComponent(id)}`),
    enabled: Boolean(ws && id),
  });
}
