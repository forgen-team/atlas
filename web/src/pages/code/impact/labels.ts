import { t, type MessageKey } from "@/src/shared/i18n";
import type { Certainty } from "./api";

/** 연결 확실성(설계 §3 S6·§5.3): 기호 + 이름 — 기호만으로 뜻을 전하지 않는다. */
export const CERTAINTY: Record<Certainty | "history", { mark: string; label: MessageKey; tone: string }> = {
  static: { mark: "■", label: "code.cert.static", tone: "text-fg" },
  scip: { mark: "■", label: "code.cert.scip", tone: "text-fg" },
  string_match: { mark: "▧", label: "code.cert.string_match", tone: "text-fg-secondary" },
  file_import: { mark: "▢", label: "code.cert.file_import", tone: "text-fg-secondary" },
  name_only: { mark: "□", label: "code.cert.name_only", tone: "text-warning" },
  related: { mark: "◌", label: "code.cert.related", tone: "text-fg-muted" },
  history: { mark: "░", label: "code.cert.history", tone: "text-fg-muted" },
};

/** 엣지 종류: 이 노드가 바뀐 쪽을 어떻게 쓰는지. */
const EDGE_KIND: Record<string, MessageKey> = {
  submodule: "code.ek.submodule",
  call_resolved: "code.ek.call_resolved",
  call_name_only: "code.ek.call_name_only",
  http: "code.ek.http",
  db: "code.ek.db",
  db_shared: "code.ek.db_shared",
  sibling: "code.ek.sibling",
  co_dependency: "code.ek.co_dependency",
  test_pair: "code.ek.test_pair",
  field: "code.ek.field",
  same_target: "code.ek.same_target",
  helper: "code.ek.helper",
};
export const edgeKindText = (kind: string) => (EDGE_KIND[kind] ? t(EDGE_KIND[kind]) : kind);

/** 보지 못한 것 종류(internal/extract unseen.kind). */
const UNSEEN_KIND: Record<string, MessageKey> = {
  parse_error: "code.uk.parse_error",
  dynamic_import: "code.uk.dynamic_import",
  computed_call: "code.uk.computed_call",
  event_string: "code.uk.event_string",
  import_unresolved: "code.uk.import_unresolved",
  submodule_unlinked: "code.uk.submodule_unlinked",
  route_dynamic_path: "code.uk.route_dynamic_path",
  route_prefix_unknown: "code.uk.route_prefix_unknown",
  http_dynamic_url: "code.uk.http_dynamic_url",
  http_unmatched: "code.uk.http_unmatched",
};
export const unseenKindText = (kind: string) => (UNSEEN_KIND[kind] ? t(UNSEEN_KIND[kind]) : kind);

const SUMMARY_STATUS: Record<string, MessageKey> = {
  disabled: "code.summary.disabled",
  consent_required: "code.summary.consent_required",
  budget: "code.summary.budget",
  unavailable: "code.summary.unavailable",
  error: "code.summary.error",
};
export const summaryStatusText = (status: string) => (SUMMARY_STATUS[status] ? t(SUMMARY_STATUS[status]) : undefined);

/** 먼저 볼 파일 점수의 이유(ranked.reasons). */
const RANK_REASON: Record<string, MessageKey> = {
  node: "code.reason.node", use: "code.reason.use", coupled: "code.reason.coupled",
  "related:sibling": "code.reason.sibling", "related:co_dependency": "code.reason.co_dependency", "related:test_pair": "code.reason.test_pair",
};
export const rankReasonText = (reason: string) => (RANK_REASON[reason] ? t(RANK_REASON[reason]) : reason);
