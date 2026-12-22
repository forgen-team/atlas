import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { useLocation } from "react-router-dom";
import { describe, expect, it } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import { tIn } from "@/src/shared/i18n/core";
import type { ChangeSummary, ChangeWeek, NoteBreak, NoteFeature, WeekNote } from "../api";
import { breakLabel, fileName, reachHow, refLabel, refLabels, refTitle, releaseShort, rowTime, shortPaths, userResult, weekRange, weekRepos, weekShort } from "../format";

const SUMMARY: ChangeSummary = {
  id: "c2", sourceId: "src1", repo: "shop-backend", branch: "develop", kind: "change", prevCommit: "aaaaaaa1111", commit: "bbbbbbb2222",
  committedAt: "2026-12-17T01:00:00Z", recordedAt: "2026-12-17T01:05:00Z", commitCount: 3, added: 1, removed: 1, changed: 2, renamed: 0, breaking: 0, affected: 4, impactRunId: "", error: "",
};
const START: ChangeSummary = { ...SUMMARY, id: "c1", kind: "start", prevCommit: "", commit: "aaaaaaa1111", commitCount: 0, added: 0, removed: 0, changed: 0, affected: 0 };
const OTHER: ChangeSummary = { ...SUMMARY, id: "c3", repo: "shop-frontend", branch: "main" };

const WEEK: ChangeWeek = {
  start: "2026-12-14", end: "2026-12-20", changes: 3, commits: 6, added: 2, removed: 1, changed: 4, renamed: 1, breaking: 2, missed: 1, unchecked: 1,
  highlights: { added: [], removed: [], changed: [], renamed: [], breaking: [] },
  items: [SUMMARY, START, OTHER],
};
const EARLIER: ChangeWeek = {
  ...WEEK, start: "2026-12-07", end: "2026-12-13", changes: 1, commits: 2, missed: 0, unchecked: 0, items: [{ ...START, id: "c0" }],
};

const MISSED: NoteBreak = {
  key: "break:shop-backend:route:GET /coupons", repo: "shop-backend", changeId: "c2", commit: "bbbbbbb2222", committedAt: "2026-12-17T01:00:00Z",
  kind: "route", change: "removed", name: "GET /coupons", file: "shop-backend:src/coupons.ts", line: 3, checked: true, still: 1,
  users: [
    { file: "shop-frontend:src/api/coupons.ts", line: 12, via: "http", still: true, text: "fetch('/coupons')" },
    { file: "shop-frontend:src/old.ts", line: 4, via: "http", still: false, text: "fetch('/coupons') // old" },
  ],
  was: [{ op: "-", old: 3, text: "router.get('/coupons', list)" }],
};
const UNCHECKED: NoteBreak = { ...MISSED, key: "break:shop-backend:table:coupons", kind: "table", name: "coupons", checked: false, still: 0, users: [] };
const SETTLED: NoteBreak = {
  ...MISSED, key: "break:shop-backend:export:makeCoupon", kind: "export", change: "renamed", name: "makeCoupon", to: "createCoupon", still: 0,
  users: [{ file: "shop-backend:src/a.ts", line: 1, via: "import" }, { file: "shop-backend:src/b.ts", line: 2, via: "import" }], moreUsers: 1,
};
const ORDERS: NoteFeature = {
  key: "feature:orders", id: "orders", name: "주문",
  repos: [
    { repo: "shop-backend", changeId: "c2", commit: "bbbbbbb2222", files: ["shop-backend:src/orders.ts"],
      symbols: [{ name: "createOrder", kind: "function", file: "shop-backend:src/orders.ts", line: 10, lines: [{ op: "+", new: 11, text: "validate(order)" }] }], moreSymbols: 5 },
    { repo: "shop-frontend", changeId: "c3", commit: "bbbbbbb2222", files: ["shop-frontend:src/order.tsx"] },
  ],
};
const NOTE: WeekNote = {
  start: "2026-12-14", end: "2026-12-20", judgedAt: "2026-12-21T09:00:00Z", commits: 6,
  repos: [
    { repo: "shop-backend", branch: "develop", commits: 4, from: "aaaaaaa1111", to: "bbbbbbb2222", releases: [{ name: "release/20261216", kind: "branch" }], moreReleases: 0 },
    { repo: "shop-frontend", branch: "main", commits: 2, from: "", to: "ccccccc3333", releases: null, moreReleases: 0 },
  ],
  missed: [MISSED], unchecked: [UNCHECKED],
  added: [], changed: [ORDERS], removed: [], renamed: [],
  settled: [SETTLED, { ...SETTLED, key: "break:shop-backend:route:GET /old", kind: "route", change: "removed", name: "GET /old", to: undefined, users: [], moreUsers: 0 }],
  story: {
    builtAt: "2026-12-21T09:05:00Z", model: "m", stale: false, waiting: ["feature:orders"],
    summary: [{ text: "쿠폰 목록 API 를 없앴는데 프론트가 아직 부른다.", refs: [{ file: "shop-frontend:src/api/coupons.ts", line: 12, quote: "12\tawait http.get(\"/coupons\")", role: "지금도 옛것을 쓰는 곳" }] }],
    items: {
      [MISSED.key]: {
        title: "쿠폰 화면이 없어진 쿠폰 경로를 아직 불러 빈 목록이 보여요.", now: "프론트 쿠폰 화면이 GET /coupons 를 부른다.", then: "이 경로가 없어져 쿠폰 화면이 빈다.", todo: "`fetchCoupons` 를 새 경로로 바꾼다.",
        refs: [{ file: "shop-frontend:src/api/coupons.ts", line: 12 }, { file: "shop-backend:src/coupons.ts", line: 3 }],
      },
    },
  },
};
const EARLIER_NOTE: WeekNote = {
  ...NOTE, start: "2026-12-07", end: "2026-12-13", missed: [], unchecked: [], changed: [], settled: [SETTLED, { ...SETTLED, key: "k2" }], story: null,
};

const WS = { workspaces: [{ id: "ws1", name: "마켓", dbFile: "ws1.db", createdAt: "2026-12-01T00:00:00Z" }] };
function api(extra: Record<string, unknown> = {}) {
  return mockApi({
    "GET /v1/mode": { mode: "standalone" },
    "GET /v1/workspaces": WS,
    "GET /v1/workspaces/ws1/changes/weeks": { weeks: [WEEK, EARLIER], repos: ["shop-backend", "shop-frontend"] },
    "GET /v1/workspaces/ws1/changes/weeks/2026-12-14": NOTE,
    "GET /v1/workspaces/ws1/changes/weeks/2026-12-07": EARLIER_NOTE,
    "GET /v1/workspaces/ws1/features": { features: [] },
    ...extra,
  });
}

const ko = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("ko", k, p);
const en = (k: Parameters<typeof tIn>[1], p?: Parameters<typeof tIn>[2]) => tIn("en", k, p);

describe("변경 기록 문구", () => {
  it("목록 행의 때는 월/일 시:분, 깨지는 변경 종류와 결과 한 줄", () => {
    const at = new Date(SUMMARY.committedAt);
    expect(rowTime(SUMMARY)).toBe(`${at.getMonth() + 1}/${at.getDate()} ${String(at.getHours()).padStart(2, "0")}:${String(at.getMinutes()).padStart(2, "0")}`);
    expect(breakLabel({ kind: "column", change: "renamed", name: "orders.status", to: "orders.state", file: "be:db.sql" }, ko)).toBe("칼럼 이름 바뀜");
    expect(reachHow({ file: "be:a.ts", via: "call_resolved", from: "createOrder", depth: 1 }, ko)).toBe("호출 · createOrder 사용");
    expect(reachHow({ file: "fe:b.ts", via: "http", from: "createOrder", through: "api", depth: 2 }, ko)).toBe("API 호출 · api 거쳐 createOrder 사용");
    const route = { kind: "route" as const, change: "removed" as const, name: "GET /a", file: "be:a.ts" };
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

  it("주 기간 머리는 월 일 ~ 월 일, 목록 행은 월/일 ~ 월/일, 근거 칩은 파일이름:줄", () => {
    expect(weekRange(WEEK, ko)).toBe("12월 14일 ~ 12월 20일");
    expect(weekRange(WEEK, en)).not.toBe("");
    expect(weekShort(WEEK)).toBe("12/14 ~ 12/20");
    expect(weekRepos(WEEK)).toBe(2);
    expect(refLabel({ file: "shop-frontend:src/api/coupons.ts", line: 12 })).toBe("coupons.ts:12");
    expect(refLabel({ file: "be:a/b.go", line: 3, endLine: 9 })).toBe("b.go:3-9");
    // 함께 보이는 칩: 같은 칩은 하나로, 이름이 겹치면 위 폴더(저장소)까지 붙여 가른다
    expect(refLabels([
      { file: "auth:src/routes/users.ts", line: 1 },
      { file: "bi:src/routes/users.ts", line: 1 },
      { file: "bi:src/routes/users.ts", line: 1 },
      { file: "bi:src/x.ts", line: 4 },
    ]).map((c) => c.label)).toEqual(["auth/src/routes/users.ts:1", "bi/src/routes/users.ts:1", "x.ts:4"]);
    expect(refTitle({ file: "be:a/b.go", line: 3, endLine: 9 })).toBe("be:a/b.go:3-9");
  });
});

function Where() {
  const l = useLocation();
  return <span data-testid="where">{l.pathname + l.search}</span>;
}

describe("변경 기록 /changes — 주 목록", () => {
  it("왼쪽은 주 목록(기간 · 저장소 · 커밋 · 놓친 곳 위험색 · 확인 못 함 주의색), 기본은 가장 최근 주 — 다른 주를 고르면 ?w= 로 바뀐다", async () => {
    api();
    renderApp("/changes", <Where />);
    const nav = within(await screen.findByRole("navigation", { name: "변경 기록" }));
    expect(await screen.findByRole("heading", { level: 2, name: "12월 14일 ~ 12월 20일" })).toBeInTheDocument();
    const rows = nav.getAllByRole("link");
    expect(rows.map((l) => l.getAttribute("href"))).toEqual(["/changes?w=2026-12-14", "/changes?w=2026-12-07"]);
    expect(rows[0]).toHaveAttribute("aria-current", "page");
    expect(rows[0]).toHaveTextContent("12/14 ~ 12/20");
    expect(rows[0]).toHaveTextContent("저장소 2 · 커밋 6");
    expect(within(rows[0]!).getByText("놓친 곳 1")).toHaveClass("text-danger");
    expect(within(rows[0]!).getByText("확인 못 함 1")).toHaveClass("text-warning");
    expect(within(rows[1]!).queryByText(/놓친 곳/)).toBeNull();
    // 저장소 고르기는 없다
    expect(screen.queryByRole("combobox")).toBeNull();
    fireEvent.click(rows[1]!);
    expect(await screen.findByRole("heading", { level: 2, name: "12월 7일 ~ 12월 13일" })).toBeInTheDocument();
    expect(screen.getByTestId("where")).toHaveTextContent("/changes?w=2026-12-07");
    expect(nav.getAllByRole("link")[1]).toHaveAttribute("aria-current", "page");
  });

  it("예전 주소 ?c=<id> 와 /changes/:id 는 그 기록이 든 주(?w=)로, 못 찾으면 /changes 로", async () => {
    api();
    const a = renderApp("/changes?c=c0", <Where />);
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/changes?w=2026-12-07"));
    expect(await screen.findByRole("heading", { level: 2, name: "12월 7일 ~ 12월 13일" })).toBeInTheDocument();
    a.unmount();
    const b = renderApp("/changes/c3", <Where />);
    await waitFor(() => expect(screen.getByTestId("where")).toHaveTextContent("/changes?w=2026-12-14"));
    b.unmount();
    renderApp("/changes/nope", <Where />);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/changes"));
    expect(await screen.findByRole("heading", { level: 2, name: "12월 14일 ~ 12월 20일" })).toBeInTheDocument();
  });

  it("기록이 없으면 수집 설정으로 보내는 빈 상태", async () => {
    api({ "GET /v1/workspaces/ws1/changes/weeks": { weeks: [], repos: [] } });
    renderApp("/changes");
    expect(await screen.findByText("아직 기록이 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "수집 설정" })).toHaveAttribute("href", "/settings/collect");
  });

  it("없는 주(404)는 가장 최근 주로 가는 빈 상태", async () => {
    api();
    renderApp("/changes?w=2020-01-06");
    expect(await screen.findByText("이 주에는 기록이 없어요")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "가장 최근 주" })).toHaveAttribute("href", "/changes");
  });
});

describe("주 노트 /changes?w=", () => {
  it("머리(기간 · 저장소 · 커밋 · 판정 시각)와 요약 문장 + 근거 칩", async () => {
    api();
    renderApp("/changes?w=2026-12-14");
    const head = within(await screen.findByRole("banner", { name: "이번 주" }));
    expect(head.getByText("저장소 2")).toBeInTheDocument();
    expect(head.getByText("커밋 6")).toBeInTheDocument();
    expect(head.getByText(/코드 기준 판정$/)).toBeInTheDocument();
    const summary = within(head.getByRole("group", { name: "이번 주 요약" }));
    expect(summary.getByText(/쿠폰 목록 API 를 없앴는데/)).toBeInTheDocument();
    const chip = summary.getByRole("button", { name: "coupons.ts:12 코드 보기" });
    expect(chip).toHaveAttribute("title", "shop-frontend:src/api/coupons.ts:12");
    expect(screen.queryByText("이전 수집 기준")).toBeNull();
    // 칩을 누르면 오른쪽 서랍에 서술을 쓸 때 본 코드와 그 코드가 무엇인지
    fireEvent.click(chip);
    const drawer = within(await screen.findByRole("dialog"));
    // 제목은 칩 글자(파일:줄), 전체 경로는 무엇인지와 함께 설명 줄에
    expect(drawer.getByRole("heading", { name: "coupons.ts:12" })).toBeInTheDocument();
    expect(drawer.getByText("지금도 옛것을 쓰는 곳")).toBeInTheDocument();
    expect(drawer.getByText((_, e) => e?.tagName === "CODE" && e.textContent === "shop-frontend:src/api/coupons.ts:12")).toBeInTheDocument();
    expect(drawer.getByText(/await http\.get/)).toBeInTheDocument();
    // 원문이 없는 칩(예전에 저장된 서술)은 글자로만
    expect(screen.getAllByText(/coupons\.ts:3$/, { ignore: false }).every((e) => e.closest("code") !== null && e.closest("button") === null)).toBe(true);
  });

  it("① 놓친 곳 카드: 저장소 · 종류 · 이름, 바뀌기 전 / 바뀐 뒤 / 할 일 + 근거 칩, 아직 쓰는 곳(still 만, 저장소:파일:줄 + 코드 줄), 접힌 바뀐 코드 · 아래 확인 못 함", async () => {
    api();
    renderApp("/changes?w=2026-12-14");
    const sec = within(await screen.findByRole("region", { name: "놓친 곳" }));
    const card = within(sec.getAllByRole("listitem")[0]!);
    expect(card.getByText("라우트 삭제")).toBeInTheDocument();
    expect(card.getByText("GET /coupons")).toBeInTheDocument();
    expect(card.getByText("바뀌기 전")).toBeInTheDocument();
    // 맨 위 한 줄 제목: 무엇이 왜 바뀌었나
    expect(card.getByText(/쿠폰 화면이 없어진/)).toBeInTheDocument();
    expect(card.getByText(/이 경로가 없어져 쿠폰 화면이 빈다/)).toBeInTheDocument();
    expect(card.getByText("할 일")).toBeInTheDocument();
    // 백틱으로 감싼 식별자는 코드 글꼴로, 백틱은 보이지 않는다
    expect(card.getByText("fetchCoupons").tagName).toBe("CODE");
    expect(card.queryByText(/`/)).toBeNull();
    expect(card.getByTitle("shop-backend:src/coupons.ts:3")).toHaveTextContent("coupons.ts:3");
    expect(card.getByText("아직 쓰는 곳 1")).toBeInTheDocument();
    expect(card.getByText("shop-frontend:src/api/coupons.ts:12")).toBeInTheDocument();
    expect(card.getByText("fetch('/coupons')")).toBeInTheDocument();
    expect(card.getByText("이 호출은 이제 없는 라우트를 부름")).toBeInTheDocument();
    // 이제 안 쓰는 곳은 놓친 곳 카드에 없다
    expect(card.queryByText("shop-frontend:src/old.ts:4")).toBeNull();
    const code = card.getByRole("button", { name: "바뀐 코드" });
    expect(code).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(code);
    expect(card.getByText("router.get('/coupons', list)")).toBeVisible();
    // 확인 못 함은 같은 구역 아래
    const unchecked = within(sec.getByRole("list", { name: "확인 못 함" }));
    expect(unchecked.getByText("표 삭제")).toBeInTheDocument();
    expect(unchecked.getByText("쓰던 곳을 확인하지 못함(스냅샷 없음)")).toBeInTheDocument();
    // 옛 문구는 쓰지 않는다
    expect(screen.queryByText(/깨짐|영향 없음|깨지는 변경/)).toBeNull();
  });

  it("③ 바뀐 기능은 저장소 여럿이 한 항목 · ⑤ 함께 고쳐진 계약 변경은 접힘 · 빈 구역(새 기능·없어진 기능)은 빠짐 · ⑥ 저장소", async () => {
    api();
    renderApp("/changes?w=2026-12-14");
    const changed = within(await screen.findByRole("region", { name: "바뀐 기능" }));
    const item = within(changed.getAllByRole("listitem")[0]!);
    expect(item.getByRole("link", { name: "주문" })).toBeInTheDocument();
    expect(item.getByText("shop-backend")).toBeInTheDocument();
    expect(item.getByText("shop-frontend")).toBeInTheDocument();
    // 서술이 아직 없고 다음 수집에서 쓸 항목은 「서술 준비 중」
    expect(item.getByText("서술 준비 중")).toBeVisible();
    // 다음 수집으로 넘긴 항목에만(서술 없는 다른 항목에는 붙지 않는다)
    expect(screen.getAllByText("서술 준비 중")).toHaveLength(1);
    fireEvent.click(item.getByRole("button", { name: "바뀐 코드" }));
    expect(item.getByText("createOrder")).toBeVisible();
    expect(screen.queryByRole("region", { name: "새 기능" })).toBeNull();
    expect(screen.queryByRole("region", { name: "없어진 기능" })).toBeNull();
    const settled = within(screen.getByRole("region", { name: "함께 고쳐진 계약 변경" }));
    const toggle = settled.getByRole("button", { name: /함께 고쳐진 계약 변경/ });
    expect(toggle).toHaveAttribute("aria-expanded", "false");
    fireEvent.click(toggle);
    expect(settled.getByText("makeCoupon → createCoupon")).toBeVisible();
    expect(settled.getByText("쓰던 곳 3곳 모두 함께 고침")).toBeVisible();
    expect(settled.queryByText("GET /old")).toBeNull();
    // 쓰던 곳이 없던 계약 변경은 따로 접힌 구역 — 「함께 고침」에 섞지 않는다
    const unused = within(screen.getByRole("region", { name: "쓰던 곳이 없던 계약 변경" }));
    fireEvent.click(unused.getByRole("button", { name: /쓰던 곳이 없던 계약 변경/ }));
    expect(unused.getByText("GET /old")).toBeVisible();
    const repos = within(screen.getByRole("list", { name: "저장소" }));
    expect(repos.getByText("aaaaaaa..bbbbbbb")).toBeInTheDocument();
    expect(repos.getByText("20261216")).toBeInTheDocument();
    expect(repos.getByText("ccccccc")).toBeInTheDocument();
  });

  it("놓친 곳·확인 못 함이 없으면 「놓친 곳 없음」과 함께 고쳐진 수, 서술이 없어도 사실만으로 보인다", async () => {
    api();
    renderApp("/changes?w=2026-12-07");
    const sec = within(await screen.findByRole("region", { name: "놓친 곳" }));
    expect(sec.getByText("놓친 곳 없음")).toBeInTheDocument();
    expect(sec.getByText("계약 변경 2건은 쓰던 곳이 모두 함께 고쳐짐")).toBeInTheDocument();
    expect(screen.queryByRole("group", { name: "이번 주 요약" })).toBeNull();
    expect(screen.queryByRole("region", { name: "바뀐 기능" })).toBeNull();
    expect(screen.getByRole("region", { name: "함께 고쳐진 계약 변경" })).toBeInTheDocument();
  });

  it("진행 중인 주는 서술 없이 사실만, 머리에 「주가 끝난 뒤 한 번 써요」 한 줄(끝난 주에는 없음)", async () => {
    api({ "GET /v1/workspaces/ws1/changes/weeks/2026-12-07": { ...EARLIER_NOTE, ongoing: true } });
    renderApp("/changes?w=2026-12-07");
    const line = await screen.findByText("아직 진행 중인 주예요. 서술은 주가 끝난 뒤(월요일) 한 번 써요.");
    expect(line.closest("header")).toHaveAttribute("aria-label", "이번 주");
    expect(screen.queryByRole("group", { name: "이번 주 요약" })).toBeNull();
  });

  it("끝난 주에는 진행 중 안내가 없다", async () => {
    api();
    renderApp("/changes?w=2026-12-14");
    await screen.findByRole("group", { name: "이번 주 요약" });
    expect(screen.queryByText(/아직 진행 중인 주예요/)).toBeNull();
  });

  it("서술이 이전 수집 기준이면 「이전 수집 기준」, 없어진 기능 아래 이름 바뀜", async () => {
    api({
      "GET /v1/workspaces/ws1/changes/weeks/2026-12-14": {
        ...NOTE, story: { ...NOTE.story, stale: true },
        removed: [{ key: "feature:coupons", id: "coupons", name: "쿠폰", repos: [{ repo: "shop-backend", changeId: "c2", commit: "b", files: [] }] }],
        renamed: [{ repo: "shop-frontend", id: "d", name: "할인", prevId: "c", prevName: "쿠폰함" }],
      },
    });
    renderApp("/changes");
    expect(await screen.findAllByText("이전 수집 기준")).toHaveLength(1); // 주 요약에 한 번만
    const removed = within(screen.getByRole("region", { name: "없어진 기능" }));
    expect(removed.getByText("쿠폰")).toBeInTheDocument();
    const renamed = within(removed.getByRole("list", { name: "이름 바뀜" }));
    expect(renamed.getByText("쿠폰함")).toBeInTheDocument();
    expect(renamed.getByRole("link", { name: "할인" })).toHaveAttribute("href", expect.stringContaining("d"));
  });
  it("바뀌기 전/뒤/할 일이 앞 항목과 같은 항목은 제목과 「같은 변경」 한 줄만", async () => {
    api({
      "GET /v1/workspaces/ws1/changes/weeks/2026-12-14": {
        ...NOTE,
        story: { ...NOTE.story, waiting: [], items: { ...NOTE.story!.items, [ORDERS.key]: {
          title: "주문도 같은 쿠폰 경로 변경을 받아요.", same: MISSED.key, sameName: "GET /coupons",
          refs: [{ file: "shop-backend:src/coupons.ts", line: 3, quote: "3\trouter.get('/coupons', list)", role: "바뀌기 전 코드" }],
        } } },
      },
    });
    renderApp("/changes?w=2026-12-14");
    const changed = within(await screen.findByRole("region", { name: "바뀐 기능" }));
    const item = within(changed.getAllByRole("listitem")[0]!);
    expect(item.getByText("주문도 같은 쿠폰 경로 변경을 받아요.")).toBeVisible();
    expect(item.getByText(/「GET \/coupons」 항목과 같은 변경이에요/)).toBeVisible();
    expect(item.queryByText("바뀌기 전")).toBeNull();
    // 근거 칩은 「같은 변경」 줄 끝에 한 번
    expect(item.getAllByRole("button", { name: /coupons\.ts:3/ })).toHaveLength(1);
  });
});
