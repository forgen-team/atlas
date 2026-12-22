import { fireEvent, screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import { tIn } from "@/src/shared/i18n/core";
import { formatTime } from "@/src/shared/lib/format";
import type { ImpactRun } from "@/src/pages/code/impact/api";
import type { Change, ChangeSummary, ChangeWeek } from "../api";
import { breakLabel, changeMeta, changeTitle, fileName, groupChanged, reachHow, shortPaths, weekLines, weekLineText, weekRange } from "../format";

const SUMMARY: ChangeSummary = {
  id: "c2", sourceId: "src1", repo: "shop-backend", branch: "develop", kind: "change", prevCommit: "aaaaaaa1111", commit: "bbbbbbb2222",
  committedAt: "2026-12-17T01:00:00Z", recordedAt: "2026-12-17T01:05:00Z", commitCount: 3, added: 1, removed: 1, changed: 2, renamed: 0, breaking: 0, affected: 4, impactRunId: "", error: "",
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

const WEEK: ChangeWeek = {
  start: "2026-12-14", end: "2026-12-20", changes: 3, commits: 6, added: 2, removed: 1, changed: 4, renamed: 1, breaking: 2,
  highlights: {
    added: ["환불", "포인트"], removed: ["쿠폰"], changed: ["주문", "결제"], renamed: [{ id: "d", name: "할인", prevId: "c", prevName: "쿠폰함" }],
    breaking: [{ kind: "route", change: "removed", name: "GET /coupons", file: "shop-backend:src/coupons.ts", line: 3 }],
  },
  items: [SUMMARY, START, OTHER],
};
const EARLIER: ChangeWeek = {
  ...WEEK, start: "2026-12-07", end: "2026-12-13", changes: 1, added: 0, removed: 0, changed: 0, renamed: 0, breaking: 0,
  highlights: { added: [], removed: [], changed: [], renamed: [], breaking: [] }, items: [{ ...START, id: "c0" }],
};

const WS = { workspaces: [{ id: "ws1", name: "마켓", dbFile: "ws1.db", createdAt: "2026-12-01T00:00:00Z" }] };
function api(extra: Record<string, unknown> = {}) {
  return mockApi({
    "GET /v1/mode": { mode: "standalone" },
    "GET /v1/workspaces": WS,
    "GET /v1/workspaces/ws1/changes": { items: [SUMMARY, START, OTHER] },
    "GET /v1/workspaces/ws1/changes/weeks": { weeks: [WEEK, EARLIER], repos: ["shop-backend", "shop-frontend"] },
    "GET /v1/workspaces/ws1/changes/c2": DETAIL,
    "GET /v1/workspaces/ws1/changes/c1": { ...START, commits: [], features: null },
    "GET /v1/workspaces/ws1/features": { features: [] },
    ...extra,
  });
}

const ko = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("ko", k, p);
const en = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("en", k, p);

describe("변경 기록 목록 문구", () => {
  it("제목은 저장소 · 브랜치 짧은커밋, 보조 줄은 커밋 · 깨지는 변경 · 추가 · 삭제 · 이름 변경 · 개선(상세와 같은 순서) · 영향 기능 수 · 시각, 커밋 수 말고는 0인 것을 뺀다", () => {
    expect(changeTitle(SUMMARY)).toBe("shop-backend · develop bbbbbbb");
    expect(changeMeta(SUMMARY, ko)).toBe(`커밋 3 · 기능 추가 1 · 기능 삭제 1 · 기능 개선 2 · 영향 기능 4 · ${formatTime(SUMMARY.committedAt)}`);
    expect(changeMeta({ ...SUMMARY, added: 0, removed: 0, renamed: 1, breaking: 5 }, ko)).toBe(`커밋 3 · 깨지는 변경 5 · 이름 변경 1 · 기능 개선 2 · 영향 기능 4 · ${formatTime(SUMMARY.committedAt)}`);
    expect(changeMeta({ ...SUMMARY, added: 0, removed: 0, changed: 0, affected: 0, commitCount: 0 }, ko)).toBe(`커밋 0 · ${formatTime(SUMMARY.committedAt)}`);
    expect(changeMeta(START, ko)).toBe(`기준 시작(비교할 이전 기록 없음) · ${formatTime(START.committedAt)}`);
    expect(changeMeta({ ...SUMMARY, committedAt: "", recordedAt: "" }, en)).toBe("Commits 3 · Added 1 · Removed 1 · Improved 2 · Affected features 4");
    expect(fileName("src/a/one.ts")).toBe("one.ts");
  });

  it("함께 보이는 파일 이름이 겹치면 갈리는 데까지 위 폴더를 붙인다", () => {
    expect(shortPaths(["be:src/a/routes/x.ts", "be:src/b/routes/x.ts", "be:src/y.ts"])).toEqual(["a/routes/x.ts", "b/routes/x.ts", "y.ts"]);
    expect(shortPaths(["be:src/x.ts", "fe:src/x.ts"])).toEqual(["be/src/x.ts", "fe/src/x.ts"]);
    expect(shortPaths(["be:src/x.ts", "be:src/x.ts"])).toEqual(["x.ts", "x.ts"]);
  });

  it("개선 항목은 바뀐 심볼이 똑같은 기능끼리 묶고(파일 합침), 바뀐 심볼이 없는 기능은 묶지 않는다", () => {
    const sym = (name: string) => ({ name, file: "be:src/rules.ts", line: 1, lines: [] });
    const groups = groupChanged([
      { id: "a", name: "가", files: ["be:src/rules.ts", "be:src/a.ts"], symbols: [sym("x"), sym("y")] },
      { id: "b", name: "나", files: ["be:src/rules.ts", "be:src/b.ts"], symbols: [sym("y"), sym("x")] },
      { id: "c", name: "다", files: ["be:src/rules.ts"], symbols: [sym("x")] },
      { id: "d", name: "라", files: ["be:src/d.ts"] },
      { id: "e", name: "마", files: ["be:src/e.ts"] },
    ]);
    expect(groups.map((g) => g.features.map((f) => f.id).join("+"))).toEqual(["a+b", "c", "d", "e"]);
    expect(groups[0]!.files).toEqual(["be:src/rules.ts", "be:src/a.ts", "be:src/b.ts"]);
  });

  it("주 머리는 기간, 분류마다 한 줄(깨지는 변경 → 추가 → 삭제 → 이름 변경 → 개선): 수와 이름, 이름이 안 실린 나머지는 「외 n」, 0인 분류는 뺀다", () => {
    expect(weekRange(WEEK, ko)).toBe("12월 14일 – 12월 20일");
    expect(weekLines(WEEK, ko).map((l) => weekLineText(l, ko))).toEqual([
      "깨지는 변경 2: 라우트 삭제 GET /coupons 외 1", "추가 2: 환불, 포인트", "삭제 1: 쿠폰", "이름 변경 1: 쿠폰함 → 할인", "개선 4: 주문, 결제 외 2",
    ]);
    expect(weekLines(WEEK, ko)[0]!.items[0]!.title).toBe("shop-backend:src/coupons.ts:3");
    // 이름이 하나도 안 실린 분류는 수만
    expect(weekLines({ ...WEEK, highlights: { ...WEEK.highlights, changed: [] } }, en).map((l) => weekLineText(l, en)).at(-1)).toBe("Improved 4");
    expect(weekLineText(weekLines({ ...WEEK, added: 6, highlights: { ...WEEK.highlights, added: ["A", "B", "C", "D", "E"] } }, ko)[1]!, ko)).toBe("추가 6: A, B, C, D, E 외 1");
    expect(weekLines(EARLIER, ko)).toEqual([]);
    expect(breakLabel({ kind: "column", change: "renamed", name: "orders.status", to: "orders.state", file: "be:db.sql" }, ko)).toBe("칼럼 이름 바뀜");
    expect(reachHow({ file: "be:a.ts", via: "call_resolved", from: "createOrder", depth: 1 }, ko)).toBe("호출 · createOrder 사용");
    expect(reachHow({ file: "fe:b.ts", via: "http", from: "createOrder", through: "api", depth: 2 }, ko)).toBe("API 호출 · api 거쳐 createOrder 사용");
  });
});

describe("변경 기록 /changes", () => {
  it("주마다 묶어 최근 주 먼저: 기간 머리 · 분류 줄(수와 이름, 위치는 title) · 그 주의 기록 행(실패한 기록은 위험 표시), 저장소가 둘 이상이면 저장소 고르기", async () => {
    api();
    renderApp("/changes");
    const week = within(await screen.findByRole("region", { name: "12월 14일 – 12월 20일" }));
    expect(week.getByRole("heading", { name: "12월 14일 – 12월 20일" })).toBeInTheDocument();
    const lines = week.getAllByRole("listitem").slice(0, 5).map((li) => li.textContent);
    expect(lines).toEqual(["깨지는 변경 2: 라우트 삭제 GET /coupons 외 1", "추가 2: 환불, 포인트", "삭제 1: 쿠폰", "이름 변경 1: 쿠폰함 → 할인", "개선 4: 주문, 결제 외 2"]);
    expect(week.getByText("라우트 삭제 GET /coupons")).toHaveAttribute("title", "shop-backend:src/coupons.ts:3");
    // 요약 줄은 분류 줄과 겹쳐 없앴다
    expect(week.queryByText(/^기능 추가 2 ·/)).toBeNull();
    const list = within(week.getByRole("list", { name: "12월 14일 – 12월 20일" }));
    expect(list.getAllByRole("link").map((l) => l.getAttribute("href"))).toEqual(["/changes/c2", "/changes/c1", "/changes/c3"]);
    expect(list.getByText("shop-backend · develop bbbbbbb")).toBeInTheDocument();
    expect(list.getByText(/^기준 시작\(비교할 이전 기록 없음\)/)).toBeInTheDocument();
    const earlier = within(screen.getByRole("region", { name: "12월 7일 – 12월 13일" }));
    expect(earlier.getByText("기능 변화 없음")).toBeInTheDocument();
    expect(earlier.getByRole("link")).toHaveAttribute("href", "/changes/c0");
    const regions = screen.getAllByRole("region").map((r) => r.getAttribute("aria-label"));
    expect(regions.indexOf("12월 14일 – 12월 20일")).toBeLessThan(regions.indexOf("12월 7일 – 12월 13일"));
    expect(screen.getByText("저장소")).toBeInTheDocument();
  });

  it("기록이 없으면 수집 설정으로 보내는 빈 상태", async () => {
    api({ "GET /v1/workspaces/ws1/changes/weeks": { weeks: [], repos: [] } });
    renderApp("/changes");
    expect(await screen.findByText("아직 기록이 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "수집 설정" })).toHaveAttribute("href", "/settings/collect");
    expect(screen.queryByText("저장소")).toBeNull();
  });
});

describe("변경 기록 하나 /changes/:id", () => {
  it("요약 → 바뀐 기능(추가·삭제·개선, 파일 셋 + n개 더) → 영향 없음 한 줄 → 커밋(10개 + n개 더)", async () => {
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

  it("개선 항목은 바뀐 함수(종류·경로:줄)와 바뀐 줄 -/+ 전후, 쓰는 곳(경로:줄 · 심볼 · 이어지는 방식)을 펼쳐 보이고, 이름 변경·깨지는 변경(쓰던 곳·아직 씀·저장 상한)은 따로", async () => {
    const lines = Array.from({ length: 2 }, (_, i) => [
      { op: "-" as const, old: 10 + i * 30, text: `  return total${i}`, gap: i > 0 },
      { op: "+" as const, new: 10 + i * 30, text: `  return total${i} - discount` },
    ]).flat();
    const breaking = Array.from({ length: 12 }, (_, i) => ({ kind: i === 0 ? "route" as const : "export" as const, change: "removed" as const, name: `helper${i}`, file: "shop-backend:src/util.ts", line: i + 1, checked: i < 2 }));
    api({
      "GET /v1/workspaces/ws1/changes/c2": {
        ...DETAIL,
        features: {
          added: [{ id: "refunds", name: "환불", files: ["shop-backend:src/refunds.ts", "shop-backend:src/admin/routes/index.ts", "shop-backend:src/shop/routes/index.ts"] }],
          removed: [],
          renamed: [{ id: "discount", name: "할인", prevId: "coupons", prevName: "쿠폰" }],
          changed: [
            {
              id: "orders", name: "주문", files: ["shop-backend:src/orders.ts"],
              symbols: [{ name: "createOrder", kind: "function", file: "shop-backend:src/orders.ts", line: 8, endLine: 20, lines, more: 3 }],
              moreSymbols: 2,
              reaches: [{ file: "shop-frontend:src/api/orders.ts", line: 14, symbol: "postOrder", kind: "function", via: "http", detail: "POST /api/orders → /orders", from: "createOrder", depth: 1 }],
              moreReaches: 4,
            },
            { id: "delivery", name: "배송", files: ["shop-backend:src/orders.ts", "shop-backend:src/delivery.ts"], symbols: [{ name: "createOrder", kind: "function", file: "shop-backend:src/orders.ts", line: 8, endLine: 20, lines, more: 3 }], moreSymbols: 2 },
            { id: "pay", name: "결제", files: ["shop-backend:src/pay.ts"], symbols: [{ name: "pay.ts", file: "shop-backend:src/pay.ts", new: true, lines: [{ op: "+", new: 1, text: "export const fee = 3" }] }] },
          ],
          breaking: [{
            kind: "route", change: "renamed", name: "POST /orders", to: "POST /v2/orders", file: "shop-backend:src/orders.ts", line: 8,
            users: [
              { file: "shop-frontend:src/api/orders.ts", line: 14, symbol: "postOrder", via: "http", still: true },
              { file: "shop-admin:src/orders.ts", line: 3, via: "http" },
            ],
            moreUsers: 1, still: 1, checked: true,
          }, ...breaking],
          breaksMore: 5,
        },
      },
    });
    renderApp("/changes/c2");
    const features = within(await screen.findByRole("region", { name: "바뀐 기능" }));
    // 깨지는 변경이 바뀐 기능보다 먼저
    const regions = screen.getAllByRole("region").map((r) => r.getAttribute("aria-label"));
    expect(regions.indexOf("깨지는 변경")).toBeLessThan(regions.indexOf("바뀐 기능"));
    expect(features.getByText("refunds.ts")).toHaveAttribute("title", "shop-backend:src/refunds.ts");
    // 파일 이름이 겹치면 위 폴더까지
    expect(features.getByText(/admin\/routes\/index\.ts/)).toHaveAttribute("title", "shop-backend:src/admin/routes/index.ts");
    expect(features.getByText(/shop\/routes\/index\.ts/)).toBeInTheDocument();
    expect(features.getByRole("heading", { name: "이름 변경 1" })).toBeInTheDocument();
    expect(features.getByText("쿠폰")).toBeInTheDocument();
    expect(features.getByRole("link", { name: "할인" })).toHaveAttribute("href", "/features/discount");
    // 개선 수는 기능 수, 바뀐 심볼이 같은 주문·배송은 한 항목(펼침 하나)
    expect(features.getByRole("heading", { name: "개선 3" })).toBeInTheDocument();
    expect(features.getByRole("link", { name: "배송" })).toHaveAttribute("href", "/features/delivery");
    expect(features.getAllByRole("button", { name: /^바뀐 코드/ })).toHaveLength(2);
    expect(features.getByText(/delivery\.ts/)).toBeInTheDocument();
    // 첫 개선 항목은 펼쳐져 있다: 바뀐 함수 · 바뀐 줄 · 영향 받을 수 있는 곳
    const toggle = features.getByRole("button", { name: /^바뀐 코드 3.*쓰는 곳 5/ });
    expect(toggle).toHaveAttribute("aria-expanded", "true");
    // 바뀌지 않은 줄을 건너뛴 자리에는 ⋯(이전·지금 두 칸), 줄 번호는 이전·지금 칸이 따로
    expect(features.getAllByText("⋯")).toHaveLength(2);
    expect(features.getAllByText("40")).toHaveLength(2);
    expect(features.getByText("createOrder")).toBeInTheDocument();
    expect(features.getByText("function · src/orders.ts:8")).toHaveAttribute("title", "src/orders.ts");
    expect(features.getByText("return total0")).toBeInTheDocument();
    expect(features.getByText("return total0 - discount")).toBeInTheDocument();
    expect(features.getByText("바뀐 줄 3개 더")).toBeInTheDocument();
    expect(features.getByText("바뀐 곳 2개 더")).toBeInTheDocument();
    expect(features.getByText("src/api/orders.ts:14")).toBeInTheDocument();
    expect(features.getByText("postOrder")).toBeInTheDocument();
    expect(features.getByText("API 호출 · createOrder 사용")).toBeInTheDocument();
    expect(features.getByText("4곳 더")).toBeInTheDocument();
    // 둘째부터는 접혀 있다
    expect(features.getByRole("button", { name: /^바뀐 코드 1.*쓰는 곳 0/ })).toHaveAttribute("aria-expanded", "false");
    // 쓰는 곳을 못 찾았으면 빈 상태 한 줄
    expect(features.getAllByText("바뀐 파일 밖 2단계 안에서는 쓰는 곳을 찾지 못함").length).toBeGreaterThan(0);
    const broken = within(screen.getByRole("region", { name: "깨지는 변경" }));
    expect(broken.getByRole("heading", { level: 2 })).toHaveTextContent("깨지는 변경18");
    expect(broken.getByText("라우트 이름 바뀜")).toBeInTheDocument();
    expect(broken.getByText("POST /orders → POST /v2/orders")).toBeInTheDocument();
    // 변경 전에 쓰던 곳: 펼치면 경로:줄 · 심볼 · 방식 · 아직 씀
    const users = broken.getByRole("button", { name: /^쓰던 곳 3.*아직 씀 1/ });
    expect(users).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(users);
    expect(broken.getByText("src/api/orders.ts:14")).toBeInTheDocument();
    expect(broken.getByText("아직 씀")).toBeInTheDocument();
    expect(broken.getByText("1곳 더")).toBeInTheDocument();
    // 쓰던 곳이 0이면 펼침 대신 한 줄: 라우트는 모든 저장소를 봐서 「없음」, 나머지는 저장소 안, 못 찾아봤으면 「확인 못 함」
    expect(broken.getByText("쓰던 곳 없음")).toBeInTheDocument();
    expect(broken.getByText("이 저장소 안에서 쓰던 곳 없음")).toBeInTheDocument();
    expect(broken.getAllByText("쓰던 곳 확인 못 함(스냅샷 없음)")).toHaveLength(7);
    const rows = () => broken.getByRole("list", { name: "깨지는 변경" }).children;
    expect(rows()).toHaveLength(10);
    expect(broken.queryByText(/저장 상한/)).toBeNull();
    fireEvent.click(broken.getByRole("button", { name: "3개 더 보기" }));
    expect(rows()).toHaveLength(13);
    // 머리 수 18 = 목록 13 + 저장 상한으로 빠진 5
    expect(broken.getByText("저장 상한으로 5건은 생략됨")).toBeInTheDocument();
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

  it("개선 묶음 하나뿐이면 소머리 없이 건수는 제목 옆, 앞 8개 + n개 더로 펼친다", async () => {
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
