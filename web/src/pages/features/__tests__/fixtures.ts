import type { FeatureDetail } from "../api";

/** 기능 페이지 시나리오가 같이 쓰는 기능 하나(주문) — 주 API 하나, 흐름도·규칙 없음. */
export const ORDERS: FeatureDetail = {
  id: "orders", name: "주문", named: true, nameBy: "ai", line: "주문을 받아 저장한다", words: ["order"], areaId: "sales", areaName: "판매",
  main: "be:POST /orders", routes: [{ key: "be:POST /orders", label: "POST /orders", target: "be:src/routes/orders.ts#create", callers: 1 }],
  journeys: null, sources: ["be"], files: ["be:src/routes/orders.ts"], tables: null, cards: null, owners: null, changes: 3, window: "90d", people: null, mainTables: null,
  chart: null, impact: null, rules: [],
};

/** 기능 페이지가 읽는 것들(작업 공간 · 모드 · 기능 목록 · 기능 상세). 시나리오가 덮어쓴다. */
export function featureApi(extra: Record<string, unknown> = {}, mode: object = { mode: "standalone" }): Record<string, object> {
  return {
    "GET /v1/mode": mode,
    "GET /v1/workspaces": { workspaces: [{ id: "ws1", name: "Acme Shop", dbFile: "ws1.db", createdAt: "2026-11-25T00:00:00Z" }] },
    "GET /v1/workspaces/ws1/features": { features: [ORDERS] },
    "GET /v1/workspaces/ws1/features/orders": ORDERS,
    ...extra,
  } as Record<string, object>;
}
