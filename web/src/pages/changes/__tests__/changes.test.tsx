import { fireEvent, screen, within } from "@testing-library/react";
import { useLocation } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import { tIn } from "@/src/shared/i18n/core";
import type { ImpactRun } from "@/src/pages/code/impact/api";
import type { Change, ChangeSummary, ChangeWeek } from "../api";
import { breakLabel, breakVerdict, changeTitle, fileName, groupChanged, reachHow, releaseShort, rowTime, shortPaths, userResult, weekRange } from "../format";

const SUMMARY: ChangeSummary = {
  id: "c2", sourceId: "src1", repo: "shop-backend", branch: "develop", kind: "change", prevCommit: "aaaaaaa1111", commit: "bbbbbbb2222",
  committedAt: "2026-12-17T01:00:00Z", recordedAt: "2026-12-17T01:05:00Z", commitCount: 3, added: 1, removed: 1, changed: 2, renamed: 0, breaking: 0, affected: 4, impactRunId: "", error: "",
};
const START: ChangeSummary = { ...SUMMARY, id: "c1", kind: "start", prevCommit: "", commit: "aaaaaaa1111", commitCount: 0, added: 0, removed: 0, changed: 0, affected: 0 };
const OTHER: ChangeSummary = { ...SUMMARY, id: "c3", repo: "shop-frontend", branch: "main", error: "git log failed", breaking: 2, releases: [{ name: "release/20261216", kind: "branch" }, { name: "v1.4.0", kind: "tag" }] };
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
    "GET /v1/workspaces/ws1/changes/c3": { ...OTHER, commits: [], features: { added: [], removed: [], changed: [] } },
    "GET /v1/workspaces/ws1/features": { features: [] },
    ...extra,
  });
}

const ko = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("ko", k, p);
const en = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("en", k, p);

describe("변경 기록 문구", () => {
  it("제목은 저장소 · 브랜치 짧은커밋, 목록 행의 때는 월/일 시:분, 깨지는 변경 판정과 결과 한 줄", () => {
    expect(changeTitle(SUMMARY)).toBe("shop-backend · develop bbbbbbb");
    const at = new Date(SUMMARY.committedAt);
    expect(rowTime(SUMMARY)).toBe(`${at.getMonth() + 1}/${at.getDate()} ${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`);
    expect(breakLabel({ kind: "column", change: "renamed", name: "orders.status", to: "orders.state", file: "be:db.sql" }, ko)).toBe("칼럼 이름 바뀜");
    expect(reachHow({ file: "be:a.ts", via: "call_resolved", from: "createOrder", depth: 1 }, ko)).toBe("호출 · createOrder 사용");
    expect(reachHow({ file: "fe:b.ts", via: "http", from: "createOrder", through: "api", depth: 2 }, ko)).toBe("API 호출 · api 거쳐 createOrder 사용");
    const route = { kind: "route" as const, change: "removed" as const, name: "GET /a", file: "be:a.ts" };
    expect(breakVerdict({ ...route, checked: true, still: 1 })).toBe("fix");
    expect(breakVerdict({ ...route, checked: true })).toBe("none");
    expect(breakVerdict(route)).toBe("unchecked");
    const still = { file: "fe:a.ts", via: "http", still: true, text: "fetch('/a')" };
    expect(userResult(route, still, ko)).toBe("이 호출은 이제 없는 라우트를 부름");
    expect(userResult({ ...route, change: "renamed" }, still, ko)).toBe("이 호출은 옛 경로를 부름");
    expect(userResult({ ...route, kind: "export" }, { ...still, via: "import" }, ko)).toBe("이 import 는 빌드가 깨짐");
    expect(userResult({ ...route, kind: "column" }, still, ko)).toBe("이 칼럼을 읽는 쿼리가 실패");
    // 코드 줄이 없거나 이제 안 쓰면 결과 문구도 없다
    expect(userResult(route, { ...still, text: "" }, ko)).toBe("");
    expect(userResult(route, { ...still, still: false }, ko)).toBe("");
    expect(releaseShort("release/20261221")).toBe("20261221");
    expect(releaseShort("v1.4.0")).toBe("v1.4.0");
  });

  it("함께 보이는 파일 이름이 겹치면 갈리는 데까지 위 폴더를 붙인다", () => {
    expect(fileName("src/a/one.ts")).toBe("one.ts");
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

  it("주 기간 머리는 월 일 – 월 일", () => {
    expect(weekRange(WEEK, ko)).toBe("12월 14일 – 12월 20일");
    expect(weekRange(WEEK, en)).not.toBe("");
  });
});

function Where() {
  return <span data-testid="where">{useLocation().pathname}</span>;
}

describe("변경 기록 /changes", () => {
  it("왼쪽은 주마다 묶은 날짜 목록(때 · 저장소 · 릴리즈 · 깨짐 수), 오른쪽은 가장 최근 기록 — 고르면 그 자리에서 바뀌고 주소도 바뀐다", async () => {
    api();
    renderApp("/changes", <Where />);
    const nav = within(await screen.findByRole("navigation", { name: "변경 기록" }));
    // 기본: 가장 최근 기록이 열려 있고 목록에서 골라져 있다
    expect(await screen.findByRole("heading", { level: 2, name: "shop-backend · develop bbbbbbb" })).toBeInTheDocument();
    const week = within(nav.getByRole("list", { name: "12월 14일 – 12월 20일" }));
    expect(week.getAllByRole("link").map((l) => l.getAttribute("href"))).toEqual(["/changes/c2", "/changes/c1", "/changes/c3"]);
    expect(week.getAllByRole("link")[0]).toHaveAttribute("aria-current", "page");
    expect(nav.getByRole("heading", { name: "12월 7일 – 12월 13일" })).toBeInTheDocument();
    // 행: 첫 기록은 「기준」, 릴리즈 배지(첫 것 + 나머지 수), 깨지는 변경 수, 실패한 기록은 위험 점
    const other = week.getAllByRole("link")[2]!;
    expect(other).toHaveTextContent("shop-frontend");
    // 버전 태그가 있으면 태그를 먼저, 전체 목록은 title
    expect(within(other).getByText("v1.4.0")).toBeInTheDocument();
    expect(within(other).getByTitle(/^release\/20261216\s+v1\.4\.0$/)).toBeInTheDocument();
    expect(within(other).getByText("+1")).toBeInTheDocument();
    expect(within(other).getByText("깨짐 2")).toHaveAttribute("title", "깨지는 변경 2");
    expect(within(other).getByRole("img", { name: "기록 실패" })).toBeInTheDocument();
    expect(within(week.getAllByRole("link")[1]!).getByText("기준")).toBeInTheDocument();
    // 주 분류 줄은 없다(상세 머리가 말한다)
    expect(screen.queryByText(/^추가 2:/)).toBeNull();
    fireEvent.click(other);
    expect(await screen.findByRole("heading", { level: 2, name: "shop-frontend · main bbbbbbb" })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/changes/c3");
    expect(week.getAllByRole("link")[2]).toHaveAttribute("aria-current", "page");
    // 상세 머리: 릴리즈 배지 · 깨지는 변경 수
    const head = within(screen.getByRole("banner", { name: "요약" }));
    expect(head.getByText("release/20261216")).toBeInTheDocument();
    expect(head.getByText("v1.4.0")).toBeInTheDocument();
    // 고쳐야 할 것이 없으면 위험색 없이 「고쳐야 함 0」
    expect(head.getByText(/깨지는 변경 2\(고쳐야 함 0\)/)).not.toHaveClass("text-danger");
    expect(screen.getByText("git log failed")).toBeInTheDocument();
    expect(screen.getByText("저장소")).toBeInTheDocument();
  });

  it("링크로 들어오면 그 기록이 골라진 채 열린다", async () => {
    api();
    renderApp("/changes/c1");
    expect(await screen.findByText("이 저장소의 첫 기록이라 비교할 이전 기록이 없어요. 다음 커밋부터 변화가 보여요.")).toBeInTheDocument();
    const nav = within(screen.getByRole("navigation", { name: "변경 기록" }));
    expect(nav.getByRole("link", { current: "page" })).toHaveAttribute("href", "/changes/c1");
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
    expect(await screen.findByRole("heading", { level: 2, name: "shop-backend · develop bbbbbbb" })).toBeInTheDocument();
    expect(screen.getByText("aaaaaaa..bbbbbbb")).toBeInTheDocument();
    // 머리 한 줄: 커밋 · 기여자(보이는 커밋이 다면 그대로) · 기능 추가·삭제·개선 · 영향 기능
    const head = screen.getByRole("banner", { name: "요약" });
    expect(head).toHaveTextContent("커밋 3");
    expect(head).toHaveTextContent("기여자 1");
    expect(head).toHaveTextContent("기능 추가 1");
    expect(head).toHaveTextContent("영향 기능 4");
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
    // 목록 옆에서 고른 기록이라 ← 없이 섹션 처음 화면과 같은 머리줄
    expect(document.querySelector(".fg-page__back")).toBeNull();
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
        breaking: 18,
        features: {
          added: [{
            id: "refunds", name: "환불", files: ["shop-backend:src/refunds.ts", "shop-backend:src/admin/routes/index.ts", "shop-backend:src/shop/routes/index.ts"],
            parts: [
              { kind: "screen", name: "RefundPage", file: "shop-frontend:src/RefundPage.tsx", line: 4, text: "export function RefundPage() {" },
              { kind: "route", name: "POST /refunds", file: "shop-backend:src/refunds.ts", line: 7, text: "router.post('/refunds', refund)" },
            ],
            moreParts: 2,
          }],
          removed: [{
            id: "gifts", name: "선물", files: ["shop-backend:src/gifts.ts"],
            parts: [
              { kind: "table", name: "gifts", file: "shop-backend:src/gifts.ts", line: 2, text: "CREATE TABLE gifts (" },
              ...Array.from({ length: 13 }, (_, i) => ({ kind: "function" as const, name: `gift${i}`, file: "shop-backend:src/gifts.ts", line: 10 + i, text: `export function gift${i}() {` })),
            ],
            users: [{ file: "shop-frontend:src/gift.ts", line: 9, via: "http", still: true, text: "fetch('/gifts')" }],
          }],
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
              { file: "shop-frontend:src/api/orders.ts", line: 14, symbol: "postOrder", via: "http", still: true, text: "return http.post('/orders', body)" },
              { file: "shop-admin:src/orders.ts", line: 3, via: "http", text: "http.post('/orders')" },
            ],
            moreUsers: 1, still: 1, checked: true,
            was: [{ op: "-", old: 8, text: "router.post('/orders', createOrder)" }],
            is: [{ op: "+", new: 8, text: "router.post('/v2/orders', createOrder)" }],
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
    // 개선 항목 머리에 판정: 바깥에서 쓰는 곳 n / 없음
    expect(features.getByText("바깥에서 쓰는 곳 5")).toBeInTheDocument();
    expect(features.getByText("2단계 안 바깥에서 쓰는 곳 없음")).toBeInTheDocument();
    // 첫 개선 항목은 펼쳐져 있다: 바뀐 함수 · 바뀐 줄 · 영향 받을 수 있는 곳
    const toggle = features.getByRole("button", { name: /^바뀐 코드 3/ });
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
    expect(features.getByRole("button", { name: /^바뀐 코드 1/ })).toHaveAttribute("aria-expanded", "false");
    expect(features.getAllByText("바뀐 파일 밖 2단계 안에서는 쓰는 곳을 찾지 못함").length).toBeGreaterThan(0);
    // 추가된 기능: 구성 요소(종류 · 이름 · 경로:줄 · 코드 줄)
    expect(features.getByRole("button", { name: "구성 요소 4" })).toHaveAttribute("aria-expanded", "true");
    expect(features.getByText("RefundPage")).toBeInTheDocument();
    expect(features.getByText("화면")).toBeInTheDocument();
    expect(features.getByText("router.post('/refunds', refund)")).toBeInTheDocument();
    expect(features.getByText("2개 더")).toBeInTheDocument();
    // 삭제된 기능: 이전 구성 요소와 아직 쓰는 곳(코드 줄) — 고쳐야 함
    expect(features.getByText("CREATE TABLE gifts (")).toBeInTheDocument();
    // 구성 요소는 12개까지, 나머지는 눌러서
    expect(features.getByRole("button", { name: "구성 요소 14" })).toHaveAttribute("aria-expanded", "true");
    expect(features.queryByText("gift12")).toBeNull();
    fireEvent.click(features.getByRole("button", { name: "2개 더 보기" }));
    expect(features.getByText("gift12")).toBeInTheDocument();
    expect(features.getByText("fetch('/gifts')")).toBeInTheDocument();
    expect(features.getByText("쓰던 곳 1")).toBeInTheDocument();

    const broken = within(screen.getByRole("region", { name: "깨지는 변경" }));
    expect(broken.getByRole("heading", { level: 2 })).toHaveTextContent("깨지는 변경18");
    // 머리 한 줄: 깨지는 변경 n(고쳐야 함 m)
    expect(screen.getByRole("banner", { name: "요약" })).toHaveTextContent("깨지는 변경 18(고쳐야 함 1)");
    const rows = () => broken.getByRole("list", { name: "깨지는 변경" }).children;
    // 고쳐야 할 것이 먼저: 판정 · 종류 · 이름 → 새 이름, 변경 전·지금 코드, 쓰던 곳(코드 줄 · 결과 한 줄)이 펼치지 않아도 보인다
    const first = within(rows()[0] as HTMLElement);
    expect(first.getByText("고쳐야 함")).toBeInTheDocument();
    expect(first.getByText("라우트 이름 바뀜")).toBeInTheDocument();
    expect(first.getByText("POST /orders → POST /v2/orders")).toBeInTheDocument();
    expect(first.getByText("router.post('/orders', createOrder)")).toBeInTheDocument();
    expect(first.getByText("router.post('/v2/orders', createOrder)")).toBeInTheDocument();
    expect(first.getByText("쓰던 곳 3")).toBeInTheDocument();
    expect(first.getByText("아직 씀 1")).toBeInTheDocument();
    expect(first.getByText("src/api/orders.ts:14")).toBeInTheDocument();
    expect(first.getByText("return http.post('/orders', body)")).toBeInTheDocument();
    expect(first.getByText("이 호출은 옛 경로를 부름")).toBeInTheDocument();
    expect(first.getByText("이제 안 씀")).toBeInTheDocument();
    expect(first.getAllByText(/^이 호출은/)).toHaveLength(1);
    expect(first.getByText("1곳 더")).toBeInTheDocument();
    // 쓰던 곳이 0이면 찾은 범위를 밝힌 한 줄과 판정: 라우트는 모든 저장소, 나머지는 저장소 안, 못 찾아봤으면 「확인 못 함」
    expect(within(rows()[1] as HTMLElement).getByText("영향 없음")).toBeInTheDocument();
    expect(broken.getByText("쓰던 곳 없음")).toBeInTheDocument();
    expect(broken.getByText("이 저장소 안에서 쓰던 곳 없음")).toBeInTheDocument();
    expect(broken.getAllByText("쓰던 곳 확인 못 함(스냅샷 없음)")).toHaveLength(7);
    expect(broken.getAllByText("확인 못 함")).toHaveLength(7);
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
