import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import { tIn } from "@/src/shared/i18n/core";
import { formatTime } from "@/src/shared/lib/format";
import type { ImpactRun } from "@/src/pages/code/impact/api";
import type { Change, ChangeSummary } from "../api";
import { changeMeta, changeTitle, fileName } from "../format";

const SUMMARY: ChangeSummary = {
  id: "c2", sourceId: "src1", repo: "shop-backend", branch: "develop", kind: "change", prevCommit: "aaaaaaa1111", commit: "bbbbbbb2222",
  committedAt: "2026-12-17T01:00:00Z", recordedAt: "2026-12-17T01:05:00Z", commitCount: 3, added: 1, removed: 1, changed: 2, affected: 4, impactRunId: "", error: "",
};
const START: ChangeSummary = { ...SUMMARY, id: "c1", kind: "start", prevCommit: "", commit: "aaaaaaa1111", commitCount: 0, added: 0, removed: 0, changed: 0, affected: 0 };
const OTHER: ChangeSummary = { ...SUMMARY, id: "c3", repo: "shop-frontend", branch: "main", error: "git log failed" };
const commits = Array.from({ length: 12 }, (_, i) => ({ sha: `sha${String(i).padStart(4, "0")}xyz`, subject: `커밋 ${i}`, author: "kim", at: "2026-12-17T00:00:00Z" }));
const DETAIL: Change = {
  ...SUMMARY,
  commits,
  features: {
    added: [{ id: "refunds", name: "환불" }],
    removed: [{ id: "coupons", name: "쿠폰" }],
    changed: [{ id: "orders", name: "주문", files: ["src/a/one.ts", "src/b/two.ts", "src/c/three.ts", "src/d/four.ts", "src/e/five.ts"] }],
  },
};

const RUN: ImpactRun = {
  id: "run9", label: "shop-backend aaaaaaa…bbbbbbb", state: "done", createdAt: "2026-12-17T01:05:00Z",
  input: { kind: "diff", source: "src1", base: "aaaaaaa1111", head: "bbbbbbb2222" },
  graph: {
    seeds: [{ id: "n1", fileId: 1, source: "be", path: "src/routes/orders.ts", symbol: "src/routes/orders.ts#create", depth: 0, score: 1 }],
    nodes: [], uses: [], coupled: [], notes: [], truncated: false, policies: [], tests: { files: [], untested: [] },
    unseen: { counts: {}, items: [], always: [] },
    stats: { seeds: 1, nodes: 0, files: 1, sources: 1, byDepth: {}, byCertainty: {}, components: [], crossSources: 0 },
  },
};
const ORDERS = {
  id: "orders", name: "주문", named: true, nameBy: "ai", words: null, main: "be:POST /orders",
  routes: [{ key: "be:POST /orders", label: "POST /orders", target: "be:src/routes/orders.ts#create", callers: 1 }],
  journeys: null, sources: ["be"], files: ["be:src/routes/orders.ts"], tables: null, cards: null, owners: null, changes: 1, window: "90d", people: null, mainTables: null,
};

const WS = { workspaces: [{ id: "ws1", name: "마켓", dbFile: "ws1.db", createdAt: "2026-12-01T00:00:00Z" }] };
function api(extra: Record<string, unknown> = {}) {
  return mockApi({
    "GET /v1/mode": { mode: "standalone" },
    "GET /v1/workspaces": WS,
    "GET /v1/workspaces/ws1/changes": { items: [SUMMARY, START, OTHER] },
    "GET /v1/workspaces/ws1/changes/c2": DETAIL,
    "GET /v1/workspaces/ws1/changes/c1": { ...START, commits: [], features: null },
    "GET /v1/workspaces/ws1/features": { features: [] },
    ...extra,
  });
}

describe("변경 기록 목록 문구", () => {
  it("제목은 저장소 · 브랜치 짧은커밋, 보조 줄은 커밋·기능 추가·삭제·바뀐 기능·영향 받는 기능 수 · 시각, 0인 추가·삭제는 뺀다", () => {
    const ko = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("ko", k, p);
    expect(changeTitle(SUMMARY)).toBe("shop-backend · develop bbbbbbb");
    expect(changeMeta(SUMMARY, ko)).toBe(`커밋 3 · 기능 추가 1 · 기능 삭제 1 · 바뀐 기능 2 · 영향 받는 기능 4 · ${formatTime(SUMMARY.committedAt)}`);
    expect(changeMeta({ ...SUMMARY, added: 0, removed: 0 }, ko)).toBe(`커밋 3 · 바뀐 기능 2 · 영향 받는 기능 4 · ${formatTime(SUMMARY.committedAt)}`);
    expect(changeMeta(START, ko)).toBe(`기준 시작(비교할 이전 기록 없음) · ${formatTime(START.committedAt)}`);
    const en = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("en", k, p);
    expect(changeMeta({ ...SUMMARY, committedAt: "", recordedAt: "" }, en)).toBe("Commits 3 · Added 1 · Removed 1 · Changed 2 · Affected 4");
    expect(fileName("src/a/one.ts")).toBe("one.ts");
  });
});

describe("변경 기록 /changes", () => {
  it("최근 것 먼저 한 줄씩, 실패한 기록은 위험 표시, 저장소가 둘 이상이면 저장소 고르기", async () => {
    api();
    renderApp("/changes");
    const list = within(await screen.findByRole("list", { name: "변경 기록" }));
    const links = list.getAllByRole("link");
    expect(links.map((l) => l.getAttribute("href"))).toEqual(["/changes/c2", "/changes/c1", "/changes/c3"]);
    expect(list.getByText("shop-backend · develop bbbbbbb")).toBeInTheDocument();
    expect(list.getByText(/^기준 시작\(비교할 이전 기록 없음\)/)).toBeInTheDocument();
    expect(screen.getByText("저장소")).toBeInTheDocument();
  });

  it("기록이 없으면 수집 설정으로 보내는 빈 상태", async () => {
    api({ "GET /v1/workspaces/ws1/changes": { items: [] } });
    renderApp("/changes");
    expect(await screen.findByText("아직 기록이 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "수집 설정" })).toHaveAttribute("href", "/settings/collect");
    expect(screen.queryByText("저장소")).toBeNull();
  });
});

describe("변경 기록 하나 /changes/:id", () => {
  it("요약 → 바뀐 기능(추가·삭제·바뀜, 파일 셋 + n개 더) → 영향 없음 한 줄 → 커밋(10개 + n개 더)", async () => {
    api();
    renderApp("/changes/c2");
    expect(await screen.findByRole("heading", { level: 1, name: "shop-backend · develop bbbbbbb" })).toBeInTheDocument();
    expect(screen.getByText("aaaaaaa..bbbbbbb")).toBeInTheDocument();
    expect(screen.queryByText("커밋 3개")).toBeNull();
    const features = within(screen.getByRole("region", { name: "바뀐 기능" }));
    expect(features.getByRole("heading", { name: "추가 1" })).toBeInTheDocument();
    expect(features.getByRole("link", { name: "환불" })).toHaveAttribute("href", "/features/refunds");
    expect(features.getByText("쿠폰")).toBeInTheDocument();
    expect(features.queryByRole("link", { name: "쿠폰" })).toBeNull();
    expect(features.getByRole("link", { name: "주문" })).toHaveAttribute("href", "/features/orders");
    expect(features.getByText("one.ts")).toHaveAttribute("title", "src/a/one.ts");
    expect(features.queryByText(/four\.ts/)).toBeNull();
    expect(features.getByText(/2개 더/)).toBeInTheDocument();
    expect(screen.getByText("이 기록에는 영향 분석이 없어요")).toBeInTheDocument();
    const commitList = within(screen.getByRole("list", { name: "커밋" }));
    expect(commitList.getAllByRole("listitem")).toHaveLength(10);
    fireEvent.click(screen.getByRole("button", { name: "커밋 2개 더 보기" }));
    expect(commitList.getAllByRole("listitem")).toHaveLength(12);
    expect(document.querySelector(".fg-page__back")).toHaveAttribute("href", "/changes");
  });

  it("영향 분석이 끝났으면 기능별 영향(변경 영향 결과와 같은 카드)과 전체 결과 링크", async () => {
    api({
      "GET /v1/workspaces/ws1/changes/c2": { ...DETAIL, impactRunId: "run9" },
      "GET /v1/workspaces/ws1/impact/runs/run9": RUN,
      "GET /v1/workspaces/ws1/features": { features: [ORDERS] },
    });
    renderApp("/changes/c2");
    const region = within(await screen.findByRole("region", { name: "영향 받는 기능" }));
    expect(region.getByRole("link", { name: "주문" })).toHaveAttribute("href", "/features/orders");
    expect(screen.getByRole("link", { name: "전체 영향 결과 보기" })).toHaveAttribute("href", "/impact/runs/run9");
    // 「이번에 바뀐 곳」은 위 바뀐 기능 목록과 같은 기준 — 주문은 바뀜 목록에 있다
    expect(region.getByText("이번에 바뀐 곳")).toBeInTheDocument();
  });

  it("영향 카드는 번진 기능이 먼저, 이번에 바뀐 기능은 뒤로", async () => {
    const PAY = { ...ORDERS, id: "pay", name: "결제", main: "be:POST /pay", routes: [{ key: "be:POST /pay", label: "POST /pay", target: "be:src/routes/pay.ts#pay", callers: 1 }], files: ["be:src/routes/pay.ts"] };
    const graph = { ...RUN.graph!, nodes: [{ id: "n2", fileId: 2, source: "be", path: "src/routes/pay.ts", symbol: "src/routes/pay.ts#pay", depth: 1, score: 0.5 }] };
    api({
      "GET /v1/workspaces/ws1/changes/c2": { ...DETAIL, impactRunId: "run9" },
      "GET /v1/workspaces/ws1/impact/runs/run9": { ...RUN, graph },
      "GET /v1/workspaces/ws1/features": { features: [ORDERS, PAY] },
    });
    renderApp("/changes/c2");
    const region = within(await screen.findByRole("region", { name: "영향 받는 기능" }));
    const names = (await region.findAllByRole("listitem")).map((li) => li.querySelector("a")?.textContent);
    expect(names.filter((n) => n === "결제" || n === "주문")).toEqual(["결제", "주문"]);
  });

  it("영향 카드의 「이번에 바뀐 곳」은 그래프가 아니라 바뀐 기능 목록을 따른다", async () => {
    api({
      "GET /v1/workspaces/ws1/changes/c2": { ...DETAIL, impactRunId: "run9", features: { added: [], removed: [], changed: [{ id: "refunds", name: "환불", files: [] }] } },
      "GET /v1/workspaces/ws1/impact/runs/run9": RUN,
      "GET /v1/workspaces/ws1/features": { features: [ORDERS] },
    });
    renderApp("/changes/c2");
    const region = within(await screen.findByRole("region", { name: "영향 받는 기능" }));
    expect(region.getByRole("link", { name: "주문" })).toBeInTheDocument();
    expect(region.queryByText("이번에 바뀐 곳")).toBeNull();
  });

  it("바뀜 묶음 하나뿐이면 소머리 없이 건수는 제목 옆, 앞 8개 + n개 더로 펼친다", async () => {
    const many = Array.from({ length: 11 }, (_, i) => ({ id: `f${i}`, name: `기능${i}`, files: [] }));
    api({ "GET /v1/workspaces/ws1/changes/c2": { ...DETAIL, features: { added: [], removed: [], changed: many } } });
    renderApp("/changes/c2");
    const region = await screen.findByRole("region", { name: "바뀐 기능" });
    const features = within(region);
    expect(features.getByRole("heading", { level: 2 })).toHaveTextContent("바뀐 기능11");
    expect(features.queryByRole("heading", { level: 3 })).toBeNull();
    expect(features.getAllByRole("listitem")).toHaveLength(8);
    fireEvent.click(features.getByRole("button", { name: "기능 3개 더 보기" }));
    expect(features.getAllByRole("listitem")).toHaveLength(11);
    expect(features.getByRole("button", { name: "기능 접기" })).toHaveAttribute("aria-expanded", "true");
  });

  it("바뀐 기능이 없으면 한 줄, 첫 기록이면 비교 대신 한 줄", async () => {
    api({ "GET /v1/workspaces/ws1/changes/c2": { ...DETAIL, features: { added: [], removed: null, changed: [] } } });
    const first = renderApp("/changes/c2");
    expect(await screen.findByText("기능에 닿는 코드 변경이 없어요")).toBeInTheDocument();
    expect(screen.queryByRole("heading", { name: /^추가/ })).toBeNull();
    first.unmount();
    api();
    renderApp("/changes/c1");
    expect(await screen.findByText("이 저장소의 첫 기록이라 비교할 이전 기록이 없어요. 다음 커밋부터 변화가 보여요.")).toBeInTheDocument();
    expect(screen.queryByRole("region", { name: "바뀐 기능" })).toBeNull();
    expect(screen.queryByRole("region", { name: "영향 받는 기능" })).toBeNull();
  });
});
