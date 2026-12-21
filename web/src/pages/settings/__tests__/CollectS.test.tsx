import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { mockApi, renderApp, type Call } from "@/src/test/api";
import { openPageMenu } from "@/src/test/menu";
import { Where } from "./where";

const MODE = { mode: "standalone" };
const WS = { id: "ws1", name: "Acme Shop", dbFile: "ws1.db", createdAt: "2026-11-25T00:00:00Z" };
const GIT = { id: "src1", workspaceId: "ws1", name: "acme-auth-backend", path: "/repo/acme-auth-backend", enabled: true, lastOkAt: "2026-11-26T01:00:00Z" };
const JIRA = { id: "src2", workspaceId: "ws1", name: "지라", kind: "jira-claude", enabled: true, lastError: "권한이 만료됐어요" };
const JOB = { id: "j1", kind: "snapshot", state: "done", attempts: 1, createdAt: "2026-11-26T01:00:00Z", finishedAt: "2026-11-26T01:02:00Z", input: { sourceId: "src1" }, result: { commit: "abcdef123", files: 12 } };
const UNLINKED = { connection: { configured: false, agent: false }, run: null, last: null };
const LINKED = { connection: { configured: true, target: "https://witems.example.com/apps-api/atlas", agent: true }, run: null, last: { at: "2026-11-26T05:00:00Z", ok: true, trigger: "daily", seconds: 3 } };

function local(extra: Record<string, object> = {}, full: object = UNLINKED): Call[] {
  return mockApi({
    "GET /v1/mode": MODE,
    "GET /v1/workspaces": { workspaces: [WS] },
    "GET /v1/workspaces/ws1/sources": { sources: [GIT, JIRA] },
    "GET /v1/workspaces/ws1/jobs": { jobs: [JOB] },
    "GET /v1/workspaces/ws1/publish/full": full,
    ...extra,
  });
}

describe("설정 › 수집 (S)", () => {
  it("with nothing yet: Witems link with the setup command, empty workspaces, no Mac token, no page action", async () => {
    const calls = mockApi({ "GET /v1/mode": MODE, "GET /v1/workspaces": { workspaces: [] } });
    renderApp("/settings/collect");
    expect(await screen.findByText("작업 공간이 아직 없어요")).toBeInTheDocument();
    expect(screen.getByText("연결 안 됨")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "새 작업 공간" })).toHaveAttribute("href", "/settings/collect?new=1");
    fireEvent.click(screen.getByRole("button", { name: "연결" }));
    expect(await screen.findByText("atlas collector --setup && atlas collector --install-agent")).toBeInTheDocument();
    expect(screen.queryByText("맥")).toBeNull();
    expect(screen.queryByRole("button", { name: "지금 모으기" })).toBeNull();
    expect(calls.some((c) => c.url.includes("collector-token") || c.url.includes("/collection"))).toBe(false);
  });

  it("lists the workspaces and collects them all now", async () => {
    const calls = local({ "POST /v1/workspaces/ws1/collect/now": () => ({ status: 202, body: { run: { state: "collect", upload: false, startedAt: "x" } } }) });
    renderApp("/settings/collect");
    const row = await within(await screen.findByRole("list", { name: "작업 공간" })).findByRole("link", { name: /Acme Shop/ });
    expect(row).toHaveAttribute("href", "/settings/collect/ws1");
    await waitFor(() => expect(row).toHaveTextContent(/저장소 1 · 마지막 수집 .* · 실패 1/));
    expect(screen.queryByRole("button", { name: "Witems 로 올리기" })).toBeNull();
    fireEvent.click(screen.getAllByRole("button", { name: "지금 모으기" })[0]!);
    expect(await screen.findByText("모으기 시작했어요 · 작업 공간 1개")).toBeInTheDocument();
    expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/ws1/collect/now"))).toBe(true);
  });

  it("linked to Witems (decision 4): the plan is Witems', and it can send to Witems", async () => {
    const calls = local({ "POST /v1/workspaces/ws1/publish/full": () => ({ status: 202, body: { state: "preparing", progress: { phase: "", sent: 0, chunks: 0 }, startedAt: "x" } }) }, LINKED);
    renderApp("/settings/collect");
    expect(await screen.findByText("연결됨")).toBeInTheDocument();
    expect(screen.getByText(/https:\/\/witems.example.com\/apps-api\/atlas · .* 올림\(매일 자동\) · 수집 구성은 Witems 에서 정해요/)).toBeInTheDocument();
    expect(screen.getByText(/Witems 에서 고른 구성을 따라요/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Witems 에서 열기" })).toHaveAttribute("href", "https://witems.example.com/apps/atlas/settings/collect");
    expect(screen.queryByRole("link", { name: "새 작업 공간" })).toBeNull();
    fireEvent.click(within(await openPageMenu(0)).getByRole("menuitem", { name: "Witems 로 올리기" }));
    expect(await screen.findByText("Witems 로 올리는 중이에요")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "POST" && c.url.endsWith("/publish/full"))?.body).toEqual({});
  });
});

describe("설정 › 수집 › Witems 연결 끊기 (S)", () => {
  it("[연결 끊기]는 무엇이 멈추는지와 다시 연결하는 명령을 확인 창에 보이고, 확인하면 끊는다", async () => {
    let full: object = LINKED;
    const calls = local({
      "GET /v1/workspaces/ws1/publish/full": () => ({ body: full }),
      "POST /v1/witems-link/disconnect": () => { full = UNLINKED; return { body: { configured: false, agent: true, disconnected: true, planWorkspaces: 0, hintDismissed: false } }; },
    });
    renderApp("/settings/collect");
    expect(await screen.findByText("연결됨")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("button", { name: "연결 끊기" }));
    const dialog = await screen.findByRole("alertdialog", { name: "Witems 연결 끊기" });
    expect(dialog).toHaveTextContent("매일 수집과 Witems 올리기가 멈추고");
    expect(dialog).toHaveTextContent("atlas collector --setup && atlas collector --install-agent");
    fireEvent.click(within(dialog).getByRole("button", { name: "취소" }));
    await waitFor(() => expect(screen.queryByRole("alertdialog")).toBeNull());
    expect(calls.some((c) => c.url.endsWith("/disconnect"))).toBe(false);

    fireEvent.click(screen.getByRole("button", { name: "연결 끊기" }));
    fireEvent.click(within(await screen.findByRole("alertdialog")).getByRole("button", { name: "연결 끊기" }));
    expect(await screen.findByText("Witems 연결을 끊었어요")).toBeInTheDocument();
    expect(calls.filter((c) => c.method === "POST" && c.url === "/v1/witems-link/disconnect")).toHaveLength(1);
    expect(await screen.findByText("연결 안 됨")).toBeInTheDocument();
  });

  it("연결 안 됨이면 [연결 끊기]가 없다", async () => {
    local();
    renderApp("/settings/collect");
    expect(await screen.findByText("연결 안 됨")).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "연결 끊기" })).toBeNull();
  });
});

describe("설정 › 수집 › 새 작업 공간 (S)", () => {
  it("makes the workspace with its folders in one form", async () => {
    let workspaces: unknown[] = [];
    const calls = mockApi({
      "GET /v1/mode": MODE,
      "GET /v1/workspaces": () => ({ body: { workspaces } }),
      "POST /v1/workspaces": (call) => { workspaces = [{ ...WS, name: (call.body as { name: string }).name }]; return { status: 201, body: workspaces[0] }; },
      "POST /v1/workspaces/ws1/sources": (call) => ({ status: 201, body: { ...GIT, path: (call.body as { path: string }).path } }),
      "GET /v1/workspaces/ws1/sources": { sources: [GIT] },
      "GET /v1/workspaces/ws1/jobs": { jobs: [] },
      "GET /v1/workspaces/ws1/publish/full": UNLINKED,
    });
    renderApp("/settings/collect?new=1", <Where />);
    const form = await screen.findByRole("form", { name: "새 작업 공간" });
    expect(within(form).queryByText("있는 서버 사본 이어받기")).toBeNull();
    fireEvent.change(within(form).getByLabelText("폴더"), { target: { value: "relative/path" } });
    fireEvent.click(within(form).getByRole("button", { name: "구성 저장" }));
    expect(within(form).getByText("이름을 입력해 주세요.")).toBeInTheDocument();
    expect(within(form).getByText(/절대 경로를 한 줄에 하나씩/)).toBeInTheDocument();
    expect(calls.some((c) => c.method === "POST")).toBe(false);

    fireEvent.change(within(form).getByLabelText("이름"), { target: { value: "Acme Shop" } });
    fireEvent.change(within(form).getByLabelText("폴더"), { target: { value: "/repo/a\n\n/repo/b" } });
    fireEvent.click(within(form).getByRole("button", { name: "구성 저장" }));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect/ws1"));
    expect(calls.filter((c) => c.method === "POST").map((c) => c.body)).toEqual([{ name: "Acme Shop" }, { kind: "git", path: "/repo/a" }, { kind: "git", path: "/repo/b" }]);
    expect(await screen.findByRole("heading", { level: 1, name: "Acme Shop" })).toBeInTheDocument();
  });
});

describe("설정 › 수집 › 작업 공간 (S)", () => {
  it("shows the state, the folders and the sources; row ⋯ tests and pulls a source", async () => {
    const calls = local({
      "POST /v1/workspaces/ws1/sources/src2/test": { account: "me@example.com", items: 7, warnings: ["댓글 못 읽음"] },
      "POST /v1/workspaces/ws1/sources/src2/pull": { id: "j2" },
    });
    renderApp("/settings/collect/ws1");
    expect(await screen.findByRole("heading", { level: 1, name: "Acme Shop" })).toBeInTheDocument();
    expect(screen.getByText("작업 공간")).toBeInTheDocument();
    expect(await screen.findByText("지라 을 못 가져왔어요")).toBeInTheDocument();
    expect(within(screen.getByRole("list", { name: "저장소" })).getByText("acme-auth-backend")).toBeInTheDocument();
    fireEvent.click(screen.getByText("작업 기록 1"));
    expect(within(screen.getByRole("list", { name: "작업 목록" })).getByText(/abcdef1 · 파일 12개/)).toBeInTheDocument();

    const ext = screen.getByRole("list", { name: "외부 소스" });
    fireEvent.click(within(ext).getByRole("button", { name: "지라 동작" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "연결 시험" }));
    expect(await screen.findByText("연결됨: me@example.com · 볼 수 있는 항목 7개 · 주의: 댓글 못 읽음")).toBeInTheDocument();
    fireEvent.click(within(ext).getByRole("button", { name: "지라 동작" }));
    fireEvent.click(await screen.findByRole("menuitem", { name: "지금 가져오기" }));
    await waitFor(() => expect(calls.some((c) => c.url.endsWith("/src2/pull"))).toBe(true));
  });

  it("스위치 `맥이 이 작업 공간을 모음`으로 매일 수집에서 뺀다", async () => {
    let paused = false;
    const calls = local({
      "GET /v1/workspaces/ws1/publish/full": () => ({ body: { ...UNLINKED, paused } }),
      "PUT /v1/workspaces/ws1/collect/paused": (c: Call) => { paused = (c.body as { paused: boolean }).paused; return { body: { paused } }; },
    });
    renderApp("/settings/collect/ws1");
    const sw = await screen.findByRole("switch", { name: "맥이 이 작업 공간을 모음" });
    await waitFor(() => expect(sw).toBeEnabled());
    expect(sw).toBeChecked();
    fireEvent.click(sw);
    expect(await screen.findByText("일시 중지했어요")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ paused: true });
    await waitFor(() => expect(screen.getByRole("switch", { name: "맥이 이 작업 공간을 모음" })).not.toBeChecked());
  });

  it("저장소 줄 [기준 브랜치]: 그 폴더의 브랜치(기본 먼저)에서 골라 저장하고, 줄에 기준이 보인다", async () => {
    let base = "";
    const calls = local({
      "GET /v1/workspaces/ws1/sources": () => ({ body: { sources: [{ ...GIT, base: base || undefined }, JIRA] } }),
      "GET /v1/workspaces/ws1/sources/src1/branches": { branches: ["develop", "main", "feature/x"], default: "main", base: "" },
      "PUT /v1/workspaces/ws1/sources/src1/base": (c: Call) => { base = (c.body as { base: string }).base; return { body: { base } }; },
    });
    renderApp("/settings/collect/ws1");
    const repos = within(await screen.findByRole("list", { name: "저장소" }));
    fireEvent.click(repos.getByRole("button", { name: "acme-auth-backend 기준 브랜치 정하기" }));
    const trigger = await screen.findByRole("combobox", { name: "기준 브랜치" });
    expect(trigger).toHaveTextContent("지정 안 함(기록 안 함)");
    fireEvent.click(trigger);
    const menu = within(document.getElementById(trigger.getAttribute("aria-controls") ?? "")!);
    expect(menu.getAllByRole("option").map((o) => o.textContent)).toEqual(["지정 안 함(기록 안 함)", "main", "develop", "feature/x"]);
    fireEvent.click(menu.getByRole("option", { name: "main" }));
    fireEvent.click(screen.getByRole("button", { name: "저장" }));
    expect(await screen.findByText("acme-auth-backend 기준 브랜치를 저장했어요")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ base: "main" });
    expect(await screen.findByText(/기준 브랜치 main/)).toBeInTheDocument();
    expect(repos.getByRole("button", { name: "acme-auth-backend 기준 브랜치 바꾸기" })).toBeInTheDocument();
  });

  it("Witems 구성을 따르면 기준 브랜치도 Witems 가 정한다(줄 끝 버튼 없음)", async () => {
    local({ "GET /v1/workspaces/ws1/sources": { sources: [{ ...GIT, base: "develop" }, JIRA] } }, { ...LINKED, planAppliedAt: "2026-11-26T05:00:00Z" });
    renderApp("/settings/collect/ws1");
    const repos = within(await screen.findByRole("list", { name: "저장소" }));
    expect(repos.getByText(/기준 브랜치 develop/)).toBeInTheDocument();
    await screen.findByText(/Witems 에서 고른 구성을 따라요/);
    expect(repos.queryByRole("button", { name: /acme-auth-backend 기준 브랜치/ })).toBeNull();
  });

  it("Witems 구성을 따르면 스위치를 잠근다(일시 중지는 Witems 에서)", async () => {
    local({}, { ...LINKED, planAppliedAt: "2026-11-26T05:00:00Z" });
    renderApp("/settings/collect/ws1");
    await screen.findByText(/Witems 에서 고른 구성을 따라요/);
    const sw = screen.getByRole("switch", { name: "맥이 이 작업 공간을 모음" });
    expect(sw).toBeChecked();
    expect(sw).toBeDisabled();
  });

  it("adds a folder from the sheet and collects now from the page action", async () => {
    const calls = local({
      "POST /v1/workspaces/ws1/sources": () => ({ status: 201, body: GIT }),
      "POST /v1/workspaces/ws1/collect/now": () => ({ status: 202, body: { run: { state: "collect", upload: false, startedAt: "x" } } }),
    });
    renderApp("/settings/collect/ws1");
    fireEvent.click(await screen.findByRole("button", { name: "폴더 추가" }));
    const form = await screen.findByRole("form", { name: "저장소 폴더 추가" });
    // 대화창 본문 아래 여백(키트 본문은 0) — 버튼·힌트가 대화창 아래 끝에 붙지 않는다(oss-r6 S1)
    expect(form).toHaveClass("pb-6");
    fireEvent.change(within(form).getByLabelText("폴더"), { target: { value: "relative" } });
    fireEvent.click(within(form).getByRole("button", { name: "폴더 추가" }));
    expect(within(form).getByText("/ 로 시작하는 절대 경로를 입력해 주세요.")).toBeInTheDocument();
    fireEvent.change(within(form).getByLabelText("폴더"), { target: { value: "/repo/acme-auth-backend" } });
    fireEvent.click(within(form).getByRole("button", { name: "폴더 추가" }));
    expect(await screen.findByText("acme-auth-backend 저장소를 추가했어요")).toBeInTheDocument();
    expect(calls.find((c) => c.method === "POST" && c.url.endsWith("/sources"))?.body).toEqual({ kind: "git", path: "/repo/acme-auth-backend" });

    fireEvent.click(screen.getAllByRole("button", { name: "지금 모으기" })[0]!);
    expect(await screen.findByText("모으기 시작했어요")).toBeInTheDocument();
  });

  it("지금 모으기가 도는 동안 상태 단계에 진행 중을 보이고, 실패하면 이유를 보인다", async () => {
    let run: object = { state: "analyze", upload: true, startedAt: "x" };
    local({ "GET /v1/workspaces/ws1/collect/now": () => ({ body: { run } }) }, LINKED);
    renderApp("/settings/collect/ws1");
    const step = (text: string) => (_: string, el: Element | null) => el?.tagName === "SPAN" && el.textContent === text;
    expect(await screen.findByText(step("분석 진행 중"))).toBeInTheDocument();
    expect(screen.getByText(step("수집 끝남"))).toBeInTheDocument();
    run = { state: "failed", upload: true, startedAt: "x", error: "올리지 못했어요: 연결 거부" };
    expect(await screen.findByText("지금 모으기: 올리지 못했어요: 연결 거부", {}, { timeout: 5000 })).toBeInTheDocument();
  });

  it("validates the external source sheet before calling the API, then posts it", async () => {
    const calls = local({ "POST /v1/workspaces/ws1/sources/ext": () => ({ status: 201, body: { id: "src3", workspaceId: "ws1", name: "Jira", kind: "jira", enabled: true } }) });
    renderApp("/settings/collect/ws1?new=1", <Where />);
    const form = await screen.findByRole("form", { name: "외부 소스 추가" });
    fireEvent.click(within(form).getByRole("combobox", { name: "종류" }));
    fireEvent.click(await screen.findByRole("option", { name: "Jira" }));
    fireEvent.click(within(form).getByRole("button", { name: "소스 추가" }));
    expect(within(form).getAllByText("꼭 입력해 주세요.")).toHaveLength(3);
    expect(within(form).getByText("토큰을 입력해 주세요.")).toBeInTheDocument();
    expect(calls.some((c) => c.url.endsWith("/sources/ext"))).toBe(false);

    fireEvent.change(within(form).getByLabelText("이름"), { target: { value: "Jira" } });
    fireEvent.change(within(form).getByLabelText("사이트 주소"), { target: { value: "https://co.atlassian.net" } });
    fireEvent.change(within(form).getByLabelText("계정 이메일"), { target: { value: "me@example.com" } });
    fireEvent.change(within(form).getByLabelText("프로젝트 키(쉼표로 구분)"), { target: { value: "SHOP" } });
    fireEvent.click(within(form).getByLabelText("환경변수 이름", { selector: "input[type=radio]" }));
    fireEvent.change(within(form).getByLabelText("환경변수 이름", { selector: "input:not([type=radio])" }), { target: { value: "JIRA_TOKEN" } });
    fireEvent.click(within(form).getByRole("button", { name: "소스 추가" }));
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect/ws1"));
    expect(calls.find((c) => c.url.endsWith("/sources/ext"))?.body).toEqual({
      kind: "jira", name: "Jira", config: { site: "https://co.atlassian.net", email: "me@example.com", projects: ["SHOP"] }, envVar: "JIRA_TOKEN",
    });
  });

  it("opens the external source sheet from the address with the focus inside it, so Esc closes it (QA-16)", async () => {
    // 옆 시트(데스크톱)는 비모달 — 주소로 바로 열리면 포커스가 밖에 남는 쪽
    vi.stubGlobal("matchMedia", (query: string) => ({
      matches: true, media: query, onchange: null, addEventListener() {}, removeEventListener() {}, addListener() {}, removeListener() {}, dispatchEvent: () => false,
    }));
    local();
    renderApp("/settings/collect/ws1?new=1", <Where />);
    const form = await screen.findByRole("form", { name: "외부 소스 추가" });
    await waitFor(() => expect(form.contains(document.activeElement)).toBe(true));
    fireEvent.keyDown(document.activeElement!, { key: "Escape" });
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect/ws1"));
    expect(screen.queryByRole("form", { name: "외부 소스 추가" })).toBeNull();
  });

  it("follows the Witems plan (decision 4): no adding, a reason with [Witems 에서 열기]", async () => {
    local({}, { ...LINKED, planAppliedAt: "2026-11-27T01:00:00Z" });
    renderApp("/settings/collect/ws1?new=1");
    expect(await screen.findByText(/Witems 에서 고른 구성을 따라요/)).toBeInTheDocument();
    expect(screen.queryByRole("button", { name: "폴더 추가" })).toBeNull();
    expect(screen.queryByRole("link", { name: "외부 소스 추가" })).toBeNull();
    expect(screen.queryByRole("form", { name: "외부 소스 추가" })).toBeNull();
  });

  it("deletes the workspace only after typing its name", async () => {
    const calls = local({ "DELETE /v1/workspaces/ws1": () => ({ body: null }) });
    renderApp("/settings/collect/ws1", <Where />);
    expect(screen.queryByText(/데이터 삭제는 맥 단독판에서 해요/)).toBeNull();
    fireEvent.click(await screen.findByRole("button", { name: "'Acme Shop' 삭제" }));
    const dialog = await screen.findByRole("alertdialog");
    const confirm = within(dialog).getByRole("button", { name: "삭제" });
    expect(confirm).toBeDisabled();
    fireEvent.change(within(dialog).getByRole("textbox"), { target: { value: WS.name } });
    fireEvent.click(confirm);
    await waitFor(() => expect(screen.getByTestId("where").textContent).toBe("/settings/collect"));
    expect(calls.some((c) => c.method === "DELETE")).toBe(true);
  });
});

describe("설정 › 수집 › 첫 수집 직후 (S, oss-r5 U7)", () => {
  it("지금 모으기가 끝나면 저장소 줄이 '아직 수집 안 함'에서 마지막 수집 시각으로 바뀐다(새로고침 없이)", async () => {
    // 서버가 먼저 시작 → 수집 중 → 끝남. 작업 목록은 그동안 늘 비어 있어(진행 중 작업 없음) 작업 쪽 다시 읽기가 돌지 않는다.
    let phase: "idle" | "running" | "done" = "idle";
    let polls = 0;
    const calls = mockApi({
      "GET /v1/mode": MODE,
      "GET /v1/workspaces": { workspaces: [WS] },
      "GET /v1/workspaces/ws1/sources": () => ({ body: { sources: [{ ...GIT, lastOkAt: phase === "done" ? "2026-11-26T01:00:00Z" : undefined }] } }),
      "GET /v1/workspaces/ws1/jobs": { jobs: [] },
      "GET /v1/workspaces/ws1/publish/full": UNLINKED,
      "GET /v1/workspaces/ws1/collect/now": () => {
        if (phase === "idle") { return { body: { run: null } }; }
        polls += 1;
        if (polls >= 2) { phase = "done"; }
        return { body: { run: { state: phase === "done" ? "done" : "collect", upload: false, startedAt: "x" } } };
      },
      "POST /v1/workspaces/ws1/collect/now": () => { phase = "running"; return { status: 202, body: { run: { state: "collect", upload: false, startedAt: "x" } } }; },
    });
    renderApp("/settings/collect/ws1");
    expect(await screen.findByText(/아직 수집 안 함/)).toBeInTheDocument();
    fireEvent.click(screen.getAllByRole("button", { name: "지금 모으기" })[0]!);
    await waitFor(() => expect(calls.some((c) => c.method === "POST" && c.url.endsWith("/collect/now"))).toBe(true));
    await waitFor(() => expect(screen.queryByText(/아직 수집 안 함/)).toBeNull(), { timeout: 8000 });
    expect(screen.getByText(/마지막 성공/)).toBeInTheDocument();
  }, 15000);
});
