import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { mockApi, renderApp } from "@/src/test/api";
import { Where } from "./where";
import type { CollectionState, PlanWorkspace } from "../collect/collect-plan-api";
import { bitbucketRepo, groupRepos, orderRepos, suggestBitbucket } from "../collect/collect-plan-form";
import { planMeta } from "../collect/plan-status";

const MODE = { mode: "witems", readOnly: true, publishTo: "https://witems.example.com/apps-api/atlas", fullSync: true };
const ROOT = "/Users/me/repo";
const REPOS = [
  { name: "acme-shop-backend", path: `${ROOT}/shop/acme-shop-backend`, branch: "develop", branches: ["develop", "origin/develop", "origin/main", "origin/HEAD"], defaultBranch: "main", lastCommitAt: "2026-11-26T09:00:00+09:00", origin: "git@bitbucket.org:acme-team/acme-shop-backend.git" },
  { name: "acme-shop-frontend", path: `${ROOT}/shop/acme-shop-frontend`, branch: "develop", origin: "https://bitbucket.org/acme-team/acme-shop-frontend" },
  { name: "market-api", path: `${ROOT}/market/market-api`, branch: "main" },
];
const SHOP: PlanWorkspace = {
  id: "p1", name: "shop-r2", workspaceId: "ws1", repos: [`${ROOT}/shop/acme-shop-backend`, `${ROOT}/shop/gone`],
  sources: [{ kind: "jira-claude", config: { projects: ["PM"], since: "2026-08-26", maxIssuesPerRun: 300 } }],
  createdAt: "2026-11-27T00:00:00Z", updatedAt: "2026-11-27T00:00:00Z",
  applied: { at: "2026-11-27T01:00:00Z", added: 0, enabled: 0, disabled: 1, updated: 0, repos: 1, sources: 1, errors: ["/Users/me/repo/shop/gone: 이 맥의 루트 폴더 목록에 없어요"] },
  run: { at: "2026-11-27T01:00:00Z", ok: true, collectSeconds: 95, upload: { at: "2026-11-27T01:03:00Z", ok: true, size: 1153433600, gzSize: 314572800, seconds: 42 } },
};
const TOKEN = "atc_0123456789abcdefghijklmnopqrstuvwxyzABCDEFG";

function api(initial: PlanWorkspace[], collector: Record<string, unknown> | null = null, requestCheck = { at: "2026-11-27T01:00:00Z", recent: true }) {
  let workspaces = initial;
  let token = collector;
  let made = 0;
  const state = (): CollectionState => ({ workspaces, inventory: { at: "2026-11-27T01:00:00Z", roots: [ROOT], repos: REPOS }, report: { at: "x", receivedAt: "x", repos: 3 }, requestCheck });
  const collectNow = (id: string) => () => {
    workspaces = workspaces.map((w) => (w.id === id ? { ...w, request: { id: `r-${id}`, requestedAt: "z", stage: "requested" as const } } : w));
    return { status: 202, body: { request: workspaces.find((w) => w.id === id)?.request } };
  };
  const put = (id: string) => (call: { body: unknown }) => {
    workspaces = workspaces.map((w) => (w.id === id ? { ...w, ...(call.body as object), updatedAt: "z" } : w));
    return { body: workspaces.find((w) => w.id === id) };
  };
  return mockApi({
    "GET /v1/mode": MODE,
    "GET /v1/workspaces": { workspaces: [] },
    "GET /v1/collection": () => ({ body: state() }),
    "POST /v1/collection/workspaces": (call) => {
      const name = (call.body as { name: string }).name;
      const ws: PlanWorkspace = { id: `p${workspaces.length + 2}`, name, repos: [], sources: [], createdAt: "y", updatedAt: "y", applied: null, run: null };
      workspaces = [...workspaces, ws];
      return { status: 201, body: ws };
    },
    "PUT /v1/collection/workspaces/p1": put("p1"),
    "PUT /v1/collection/workspaces/p2": put("p2"),
    "PUT /v1/collection/workspaces/p3": put("p3"),
    "PUT /v1/collection/workspaces/p1/paused": (call) => {
      workspaces = workspaces.map((w) => (w.id === "p1" ? { ...w, paused: (call.body as { paused: boolean }).paused } : w));
      return { body: workspaces[0] };
    },
    "POST /v1/collection/workspaces/p1/collect-now": collectNow("p1"),
    "POST /v1/collection/workspaces/p2/collect-now": collectNow("p2"),
    "DELETE /v1/collection/workspaces/p1": () => { workspaces = workspaces.filter((w) => w.id !== "p1"); return { status: 200, body: {} }; },
    "GET /v1/import/full": { copies: [{ workspaceId: "ws9", workspace: "market-r1", sha256: "a", size: 1153433600, receivedAt: "2026-11-27T01:00:00Z" }] },
    "GET /v1/collector-token": () => ({ body: { collector: token } }),
    "POST /v1/collector-token": () => {
      made++;
      token = { id: `t${made}`, createdAt: "2026-11-27T01:00:00.000Z", lastUsedAt: null };
      return { status: 201, body: { token: made === 1 ? TOKEN : `${TOKEN}2`, collector: token } };
    },
    "DELETE /v1/collector-token": () => { token = null; return { status: 200, body: {} }; },
  });
}

describe("설정 › 수집 (W)", () => {
  it("shows the Mac section, the workspace rows and no page action", async () => {
    api([SHOP]);
    renderApp("/settings/collect");
    expect(await screen.findByText("연결된 맥이 없어요")).toBeInTheDocument();
    const list = await screen.findByRole("list", { name: "작업 공간" });
    const row = within(list).getByRole("link", { name: /shop-r2/ });
    expect(row).toHaveAttribute("href", "/settings/collect/p1");
    expect(row).toHaveTextContent(/저장소 2 · 마지막 수집 .* · 실패 1/);
    expect(screen.getByRole("link", { name: "새 작업 공간" })).toHaveAttribute("href", "/settings/collect?new=1");
    expect(screen.queryByRole("button", { name: "지금 수집" })).toBeNull();
    expect(screen.queryByText("Witems 연결")).toBeNull();
  });

  it("지금 모으기: 멈추지 않은 작업 공간마다 요청을 남기고, 행과 진행 단계에 받음을 보인다", async () => {
    const calls = api([SHOP, { ...SHOP, id: "p2", name: "market", workspaceId: "ws2", paused: true }]);
    renderApp("/settings/collect");
    fireEvent.click(await screen.findByRole("button", { name: "지금 모으기" }));
    expect(await screen.findByRole("status", { name: "진행 단계" })).toHaveTextContent("받음→수집→분석→올림");
    expect(calls.filter((c) => c.method === "POST" && c.url.endsWith("/collect-now")).map((c) => c.url)).toEqual(["/v1/collection/workspaces/p1/collect-now"]);
    expect(within(screen.getByRole("list", { name: "작업 공간" })).getByRole("link", { name: /shop-r2/ })).toHaveTextContent("지금 모으기 받음");
    expect(screen.queryByText("맥 수집기를 새 판으로 바꾸면 바로 모을 수 있어요")).toBeNull();
  });

  it("지금 모으기(작업 공간 화면): 맥이 요청을 확인하지 않으면(예전 수집기) 한 줄을 보인다", async () => {
    api([{ ...SHOP, request: { id: "r1", requestedAt: "z", stage: "upload" } }], null, { at: "", recent: false });
    renderApp("/settings/collect/p1");
    const progress = await screen.findByRole("status", { name: "진행 단계" });
    expect(progress.querySelector("[aria-current=step]")?.textContent).toBe("올림");
    expect(screen.getByText("맥 수집기를 새 판으로 바꾸면 바로 모을 수 있어요")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "지금 모으기" })).toBeNull();
  });

  it("makes a token shown once with the one-line Mac command, rotates after a confirm and revokes", async () => {
    const calls = api([]);
    renderApp("/settings/collect");
    fireEvent.click(await screen.findByRole("button", { name: "맥 연결 토큰 만들기" }));
    expect(await screen.findByLabelText("토큰")).toHaveValue(TOKEN);
    expect(screen.getByText(new RegExp(`'https://witems.example.com/apps-api/atlas' '${TOKEN}' \\| atlas collector --setup && atlas collector --install-agent`))).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "닫기" }));
    await waitFor(() => expect(screen.queryByLabelText("토큰")).toBeNull());
    expect(await screen.findByText("맥이 아직 응답하지 않았어요")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "토큰 새로 만들기" }));
    const dialog = await screen.findByRole("alertdialog");
    expect(within(dialog).getByText(/지금 토큰은 바로 못 쓰게 돼요/)).toBeInTheDocument();
    fireEvent.click(within(dialog).getByRole("button", { name: "새로 만들기" }));
    expect(await screen.findByLabelText("토큰")).toHaveValue(`${TOKEN}2`);
    fireEvent.click(screen.getByRole("button", { name: "닫기" }));

    fireEvent.click(screen.getByRole("button", { name: "맥 연결 더 보기" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "토큰 폐기" }));
    fireEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "폐기" }));
    expect(await screen.findByText("연결된 맥이 없어요")).toBeInTheDocument();
    expect(calls.filter((c) => c.url.endsWith("/collector-token") && c.method === "POST")).toHaveLength(2);
  });

  it("shows the last answer and the reported repositories", async () => {
    api([], { id: "t1", createdAt: "2026-11-26T00:00:00Z", lastUsedAt: new Date(Date.now() - 12 * 60_000).toISOString() });
    renderApp("/settings/collect");
    expect(await screen.findByText("맥 연결됨")).toBeInTheDocument();
    expect(screen.getByText("12분 전 응답 · 저장소 3개 보고")).toBeInTheDocument();
    expect(screen.getByText("작업 공간이 아직 없어요")).toBeInTheDocument();
  });
});

describe("설정 › 수집 › 새 작업 공간 (W)", () => {
  it("validates, then saves the name, the picked repositories and a source", async () => {
    const calls = api([]);
    renderApp("/settings/collect?new=1", <Where />);
    const form = await screen.findByRole("form", { name: "새 작업 공간" });
    expect(screen.getByRole("heading", { level: 1, name: "새 작업 공간" })).toBeInTheDocument();
    fireEvent.click(within(form).getByRole("button", { name: "구성 저장" }));
    expect(within(form).getByText("이름을 입력해 주세요.")).toBeInTheDocument();
    expect(within(form).getByText("저장소를 하나 이상 고르세요.")).toBeInTheDocument();

    fireEvent.change(within(form).getByLabelText("저장소 찾기"), { target: { value: "market" } });
    expect(within(form).queryByRole("checkbox", { name: "acme-shop-backend" })).toBeNull();
    fireEvent.click(within(form).getByRole("checkbox", { name: "market-api" }));
    fireEvent.change(within(form).getByLabelText("이름"), { target: { value: "마켓" } });
    fireEvent.click(within(form).getByRole("checkbox", { name: "Slack (Claude 연결)" }));
    fireEvent.click(within(form).getByRole("button", { name: "구성 저장" }));
    expect(within(form).getByText("꼭 입력해 주세요.")).toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("Slack (Claude 연결) 채널 ID(쉼표로 구분)"), { target: { value: "C0123, C0456" } });
    fireEvent.click(within(form).getByRole("button", { name: "구성 저장" }));

    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
      name: "마켓", repos: [`${ROOT}/market/market-api`], repoBases: {}, sources: [{ kind: "slack-claude", config: { channels: ["C0123", "C0456"] } }],
    }));
    expect(calls.find((c) => c.method === "POST" && c.url.endsWith("/collection/workspaces"))?.body).toEqual({ name: "마켓" });
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect"));
  });

  it("inherits a server copy from the folded list", async () => {
    const calls = api([SHOP]);
    renderApp("/settings/collect?new=1", <Where />);
    fireEvent.click(await screen.findByText("있는 서버 사본 이어받기"));
    const copies = await screen.findByRole("list", { name: "서버 사본" });
    fireEvent.click(within(copies).getByRole("button", { name: "이어받기" }));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect/p3"));
    expect(calls.find((c) => c.method === "POST")?.body).toEqual({ name: "market-r1" });
  });
});

describe("설정 › 수집 › 작업 공간 (W)", () => {
  it("shows the state, the picked repositories first and the sources, under the workspace name", async () => {
    api([SHOP]);
    renderApp("/settings/collect/p1");
    expect(await screen.findByRole("heading", { level: 1, name: "shop-r2" })).toBeInTheDocument();
    expect(screen.getByText("작업 공간")).toBeInTheDocument();
    expect(screen.getByText(/저장소 1개 · 외부 소스 1개 \(추가 0 · 켬 0 · 끔 1 · 설정 바뀜 0\) · 수집 95초 · 올림 1100\.0 MB → 압축 300\.0 MB · 42초/)).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "실패" })).getByText(/shop\/gone: 이 맥의 루트 폴더 목록에 없어요/)).toBeInTheDocument();
    expect(screen.getByRole("switch", { name: "맥이 이 작업 공간을 모음" })).toBeChecked();
    const repos = within(screen.getByRole("list", { name: "저장소 목록" })).getAllByRole("checkbox");
    expect(repos.map((c) => (c as HTMLInputElement).checked)).toEqual([true, true, false, false]);
    expect(screen.getByText("맥 목록에 없음")).toBeInTheDocument();
    const sources = screen.getByRole("list", { name: "외부 소스" });
    expect(within(sources).getByText("Jira (Claude 연결)")).toBeInTheDocument();
    expect(within(sources).getByText("PM · 2026-08-26")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "지금 수집" })).toBeNull();
    // 행을 누르면 바로 그 소스의 설정 시트(⋯ 메뉴에만 있지 않다 — 정책 24, #116)
    fireEvent.click(within(sources).getByText("Jira (Claude 연결)"));
    expect(await screen.findByRole("dialog", { name: /Jira \(Claude 연결\)/ })).toBeInTheDocument();
  });

  it("adds a source in the sheet and saves the whole plan, keeping config keys the form has no field for", async () => {
    const calls = api([SHOP]);
    renderApp("/settings/collect/p1");
    fireEvent.click(await screen.findByRole("link", { name: "외부 소스 추가" }));
    const sheet = await screen.findByRole("dialog", { name: "외부 소스 추가" });
    fireEvent.click(within(sheet).getByRole("combobox", { name: "종류" }));
    fireEvent.click(await screen.findByRole("option", { name: "Slack (Claude 연결)" }));
    fireEvent.click(within(sheet).getByRole("button", { name: "소스 추가" }));
    expect(within(sheet).getByText("꼭 입력해 주세요.")).toBeInTheDocument();
    fireEvent.change(within(sheet).getByLabelText("Slack (Claude 연결) 채널 ID(쉼표로 구분)"), { target: { value: "C0123" } });
    fireEvent.click(within(sheet).getByRole("button", { name: "소스 추가" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "외부 소스 추가" })).toBeNull());
    expect(within(screen.getByRole("list", { name: "외부 소스" })).getByText("Slack (Claude 연결)")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "PUT")).toBe(false);

    fireEvent.click(screen.getByRole("checkbox", { name: "market-api" }));
    fireEvent.click(screen.getByRole("button", { name: "구성 저장" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({
      name: "shop-r2",
      repos: [`${ROOT}/market/market-api`, `${ROOT}/shop/acme-shop-backend`, `${ROOT}/shop/gone`],
      repoBases: {},
      sources: [
        { kind: "jira-claude", config: { projects: ["PM"], since: "2026-08-26", maxIssuesPerRun: 300 } },
        { kind: "slack-claude", config: { channels: ["C0123"] } },
      ],
    }));
    expect(await screen.findByText("구성을 저장했어요 · 맥이 다음 실행 때 가져가요")).toBeInTheDocument();
  });

  it("고른 저장소 줄마다 기준 브랜치를 고르고(기본 브랜치 먼저, origin/ 뗌) [구성 저장]으로 보낸다", async () => {
    const calls = api([SHOP]);
    renderApp("/settings/collect/p1");
    const list = within(await screen.findByRole("list", { name: "저장소 목록" }));
    expect(list.queryByRole("combobox", { name: "market-api 기준 브랜치" })).toBeNull();
    const trigger = list.getByRole("combobox", { name: "acme-shop-backend 기준 브랜치" });
    fireEvent.click(trigger);
    const menu = within(document.getElementById(trigger.getAttribute("aria-controls") ?? "")!);
    expect(menu.getAllByRole("option").map((o) => o.textContent)).toEqual(["지정 안 함(기록 안 함)", "main", "develop"]);
    fireEvent.click(menu.getByRole("option", { name: "main" }));
    expect(calls.some((c) => c.method === "PUT")).toBe(false);
    fireEvent.click(screen.getByRole("button", { name: "구성 저장" }));
    await waitFor(() => expect((calls.find((c) => c.method === "PUT")?.body as { repoBases: unknown }).repoBases).toEqual({ [`${ROOT}/shop/acme-shop-backend`]: "main" }));
  });

  it("fills the Bitbucket PR source from the picked repositories", async () => {
    const calls = api([SHOP]);
    renderApp("/settings/collect/p1?new=1");
    const sheet = await screen.findByRole("dialog", { name: "외부 소스 추가" });
    fireEvent.click(within(sheet).getByRole("combobox", { name: "종류" }));
    fireEvent.click(await screen.findByRole("option", { name: "Bitbucket PR (Claude 연결)" }));
    expect(within(sheet).getByText(/고른 저장소에서 찾음: acme-team \/ acme-shop-backend/)).toBeInTheDocument();
    fireEvent.click(within(sheet).getByRole("button", { name: "고른 저장소로 채우기" }));
    expect(within(sheet).getByLabelText("Bitbucket PR (Claude 연결) Bitbucket 워크스페이스")).toHaveValue("acme-team");
    fireEvent.click(within(sheet).getByRole("button", { name: "소스 추가" }));
    await waitFor(() => expect(screen.queryByRole("dialog", { name: "외부 소스 추가" })).toBeNull());
    fireEvent.click(screen.getByRole("button", { name: "구성 저장" }));
    await waitFor(() => expect((calls.find((c) => c.method === "PUT")?.body as { sources: unknown[] }).sources).toContainEqual(
      { kind: "bitbucket-claude", config: { workspace: "acme-team", repos: ["acme-shop-backend"] } },
    ));
  });

  it("opens the source sheet from the address with the focus inside it, so Esc closes it (QA-16)", async () => {
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: true, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
    }));
    api([SHOP]);
    renderApp("/settings/collect/p1?new=1", <Where />);
    const sheet = await screen.findByRole("dialog", { name: "외부 소스 추가" });
    await waitFor(() => expect(sheet.contains(document.activeElement) && document.activeElement !== sheet).toBe(true));
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect/p1"));
    expect(screen.queryByRole("dialog", { name: "외부 소스 추가" })).toBeNull();
  });

  it("pauses with the switch", async () => {
    const calls = api([SHOP]);
    renderApp("/settings/collect/p1");
    fireEvent.click(await screen.findByRole("switch", { name: "맥이 이 작업 공간을 모음" }));
    expect(await screen.findByText("일시 중지했어요")).toBeInTheDocument();
    expect(calls.find((c) => c.url.endsWith("/paused"))?.body).toEqual({ paused: true });
    await waitFor(() => expect(screen.getByRole("switch", { name: "맥이 이 작업 공간을 모음" })).not.toBeChecked());
  });

  it("danger zone: no permanent delete, takes it out of the plan without a confirm and undoes it from the toast", async () => {
    const calls = api([SHOP]);
    renderApp("/settings/collect/p1", <Where />);
    expect(await screen.findByText(/데이터 삭제는 맥 단독판에서 해요/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: /삭제/ })).toBeNull();
    fireEvent.click(screen.getByRole("button", { name: "구성에서 빼기" }));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect"));
    expect(screen.queryByRole("alertdialog")).toBeNull();
    expect(calls.some((c) => c.method === "DELETE")).toBe(true);
    expect(await screen.findByText("'shop-r2' 을 구성에서 뺐어요")).toBeInTheDocument();

    fireEvent.click(screen.getByRole("button", { name: "되돌리기" }));
    await waitFor(() => expect(calls.filter((c) => c.method === "POST").at(-1)?.body).toEqual({ name: "shop-r2" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT" && c.url.endsWith("/p2"))?.body).toEqual({ name: "shop-r2", repos: [...SHOP.repos].sort(), repoBases: {}, sources: SHOP.sources }));
  });
});

describe("collection plan helpers", () => {
  it("reads Bitbucket origins", () => {
    expect(bitbucketRepo("git@bitbucket.org:team/a-b.git")).toEqual({ workspace: "team", slug: "a-b" });
    expect(bitbucketRepo("https://bitbucket.org/team/repo")).toEqual({ workspace: "team", slug: "repo" });
    expect(bitbucketRepo("git@github.com:team/repo.git")).toBeNull();
    expect(suggestBitbucket([REPOS[2]!.path], REPOS)).toBeNull();
  });

  it("groups by folder relative to the deepest root", () => {
    const groups = groupRepos(REPOS, ["/Users/me", ROOT], [], "");
    expect(groups.map((g) => [g.label, g.repos.length])).toEqual([["repo/market", 1], ["repo/shop", 2]]);
  });

  it("orders the repositories: picked first, then by name, with the folder as meta", () => {
    const rows = orderRepos(REPOS, [ROOT], [REPOS[2]!.path], "");
    expect(rows.map((r) => r.name)).toEqual(["market-api", "acme-shop-backend", "acme-shop-frontend"]);
    expect(rows[0]!.meta).toBe("repo/market · main");
  });

  it("says paused and never-applied in the row meta", () => {
    const now = Date.parse("2026-11-27T04:00:00Z");
    expect(planMeta({ ...SHOP, applied: { ...SHOP.applied!, errors: [] } }, now)).toBe("저장소 2 · 마지막 수집 3시간 전 · 정상");
    expect(planMeta({ ...SHOP, paused: true }, now)).toBe("저장소 2 · 마지막 수집 3시간 전 · 일시 중지");
    expect(planMeta({ ...SHOP, applied: null, run: null }, now)).toBe("저장소 2 · 마지막 수집 아직 없음 · 맥이 아직 받지 않았어요");
  });
});

describe("설정 › 수집 › 작업 공간 (W) 주소", () => {
  it("opens the plan by the server copy id too", async () => {
    api([SHOP]);
    renderApp("/settings/collect/ws1");
    expect(await screen.findByRole("heading", { level: 1, name: "shop-r2" })).toBeInTheDocument();
  });
});
