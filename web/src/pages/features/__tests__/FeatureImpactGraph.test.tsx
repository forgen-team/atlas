import { fireEvent, screen, waitFor, within } from "@testing-library/react";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { renderApp } from "@/src/test/api";
import { stubApi, Where } from "@/src/pages/knowledge/__tests__/fixtures";
import type { ImpactNode, ImpactRun } from "@/src/pages/code/impact/api";
import { featureApi } from "./fixtures";
import { READABLE_ZOOM } from "@/src/shared/lib/readable-fit";
import { GRAPH_LIMIT, PER_COLUMN } from "@/src/pages/code/impact/impactGraphModel";

const seed: ImpactNode = { id: "s101", fileId: 11, source: "shop-backend", path: "src/pay/service.ts", symbol: "src/pay/service.ts#calcDiscount", depth: 0, score: 1 };
const route: ImpactNode = { id: "s102", fileId: 12, source: "shop-backend", path: "src/pay/routes.ts", symbol: "src/pay/routes.ts#payRoute", depth: 1, score: 0.8, via: { from: "s101", kind: "call_resolved", certainty: "static" } };
const fetchPay: ImpactNode = { id: "s201", fileId: 21, source: "shop-frontend", path: "src/api/pay.ts", symbol: "src/api/pay.ts#fetchPay", depth: 2, score: 0.38,
  via: { from: "s102", kind: "http", certainty: "string_match", detail: "POST /v1/payments/:id", cross: true } };
const folded: ImpactNode = { id: "f30", fileId: 30, source: "shop-backend", path: "src/common/log.ts", depth: 2, score: 0.02, via: { from: "s102", kind: "import", certainty: "static" } };

function run(nodes: ImpactNode[]): ImpactRun {
  return {
    id: "r1", label: "calcDiscount", state: "done", createdAt: "2026-11-26T00:00:00Z", input: { kind: "symbols" },
    graph: {
      seeds: [seed], nodes, uses: [], related: [], notes: [], truncated: false, policies: [],
      coupled: [{ source: "shop-backend", path: "src/pay/constants.ts", with: "src/pay/service.ts", support: 6, confidence: 0.8, staticAlso: false, window: "365d" }],
      ranked: [{ source: "shop-backend", sourceId: "BE", path: "src/pay/routes.ts", score: 1.2, reasons: ["node", "coupled"] }],
      tests: { files: [], untested: [] }, unseen: { counts: {}, items: [], always: [] },
      stats: { seeds: 1, nodes: nodes.length, files: 3, sources: 2, byDepth: {}, byCertainty: {}, components: [], crossSources: 1 },
      more: [folded],
    } as ImpactRun["graph"],
  };
}

const PAGE = "/features/orders";

function stub(r: ImpactRun) {
  stubApi(featureApi({ "GET /v1/workspaces/ws1/impact/runs/r1": r }));
}

beforeEach(() => {
  vi.stubGlobal("ResizeObserver", class { observe() {} unobserve() {} disconnect() {} });
  vi.stubGlobal("DOMMatrixReadOnly", class { m22 = 1; });
});
afterEach(() => { vi.unstubAllGlobals(); vi.restoreAllMocks(); });

/** 영향 분석 결과의 층 그래프 — 기능 페이지 결과의 '그래프' 칩(들어올 때 `?view=graph` 면 그래프로 시작)에서 보인다. */
describe("impact layer graph on the feature page", () => {
  it("keeps the list by default and switches to the layer graph, showing evidence for a clicked file", async () => {
    stub(run([route, fetchPay]));
    renderApp(`${PAGE}?run=r1`, <Where />);
    expect(await screen.findByRole("list", { name: "깊이 1 목록" })).toBeInTheDocument();
    expect(screen.getByRole("checkbox", { name: "목록" })).toBeChecked();

    fireEvent.click(screen.getByRole("checkbox", { name: "그래프" }));
    const graph = await screen.findByRole("region", { name: "영향 층 그래프" });
    // 기능 페이지 안 전환은 주소를 바꾸지 않는다(셸의 주소 이동은 맨 위로 스크롤한다)
    expect(screen.getByTestId("where").textContent).toBe(`${PAGE}?run=r1`);
    expect(screen.queryByRole("list", { name: "깊이 1 목록" })).toBeNull();
    const routes = await within(graph).findByRole("button", { name: /src\/pay\/routes\.ts, 호출·의존 · 심볼 1/ }, { timeout: 5000 });
    expect(routes).toHaveAttribute("title", "shop-backend · src/pay/routes.ts\nservice.ts#calcDiscount → routes.ts#payRoute");
    expect(within(graph).getByText("바꾼 파일 · 1")).toBeInTheDocument();
    expect(within(graph).getByText("깊이 2 · 2")).toBeInTheDocument();
    expect(within(graph).getByText("그 밖 · 1")).toBeInTheDocument();
    expect(within(graph).getByRole("button", { name: /src\/common\/log\.ts.*접어 둔 항목/ })).toHaveStyle({ opacity: "0.45" });
    expect(within(graph).getByRole("list", { name: "층 그래프 범례" })).toHaveTextContent("같은 DB 표");

    fireEvent.click(within(graph).getByRole("button", { name: /src\/api\/pay\.ts/ }));
    const panel = within(graph).getByRole("complementary", { name: "고른 파일 근거" });
    expect(within(panel).getByText(/HTTP 호출 · 저장소 넘음/)).toBeInTheDocument();
    expect(within(panel).getByText("문자열 대조")).toBeInTheDocument();
    expect(within(panel).getByText("경로: calcDiscount → payRoute → fetchPay")).toBeInTheDocument();

    fireEvent.click(within(graph).getByRole("button", { name: /src\/pay\/routes\.ts/ }));
    expect(within(panel).getByText(/점수 1\.20 · 바뀐 코드를 부름 · 함께 자주 바뀜/)).toBeInTheDocument();

    fireEvent.click(screen.getByRole("checkbox", { name: "목록" }));
    expect(await screen.findByRole("list", { name: "깊이 1 목록" })).toBeInTheDocument();
  }, 20000);

  it("says how the list's file count and the graph's file count differ, and when the analysis kept only part (QA-30)", async () => {
    const r = run([route, fetchPay]);
    stub({ ...r, graph: { ...r.graph!, truncated: true } });
    renderApp(`${PAGE}?run=r1&view=graph`);
    const graph = await screen.findByRole("region", { name: "영향 층 그래프" });
    // 목록 첫 줄 '파일 3'(바꾼 것·영향) + 그래프만 그리는 접어 둔 log.ts · 함께 바뀌는 constants.ts = 5
    expect(within(graph).getByText(/^파일 5개/)).toBeInTheDocument();
    expect(within(graph).getByText("목록 첫 줄의 파일 3개는 직접 변경·영향만 센 수예요. 그래프는 접어 둔 곳·쓰는 것·함께 볼 곳·함께 바뀌는 파일 2개를 더 그려요.")).toBeInTheDocument();
    expect(within(graph).getByText("이어진 파일이 너무 많아 분석이 일부만 담았어요.")).toBeInTheDocument();
  });

  it("says nothing extra when the graph and the list count the same files", async () => {
    const r = run([route, fetchPay]);
    stub({ ...r, graph: { ...r.graph!, more: [], coupled: [] } });
    renderApp(`${PAGE}?run=r1&view=graph`);
    const graph = await screen.findByRole("region", { name: "영향 층 그래프" });
    expect(within(graph).getByText(/^파일 3개/)).toBeInTheDocument();
    expect(within(graph).queryByText(/목록 첫 줄의 파일/)).toBeNull();
    expect(within(graph).queryByText(/일부만 담았어요/)).toBeNull();
  });

  it("folds big columns to the top files and expands them with +k", async () => {
    const many = Array.from({ length: GRAPH_LIMIT + 3 }, (_, i): ImpactNode => ({
      id: `n${i}`, fileId: 100 + i, source: "shop-backend", path: `src/m/f${i}.ts`, depth: 1, score: i / 100, via: { from: "s101", kind: "import", certainty: "static" },
    }));
    stub(run(many));
    renderApp(`${PAGE}?run=r1&view=graph`);
    const graph = await screen.findByRole("region", { name: "영향 층 그래프" });
    const more = await within(graph).findByRole("button", { name: `+${GRAPH_LIMIT + 3 - PER_COLUMN}개` }, { timeout: 5000 });
    expect(within(graph).queryByRole("button", { name: /src\/m\/f0\.ts,/ })).toBeNull();
    fireEvent.click(more);
    expect(await within(graph).findByRole("button", { name: /src\/m\/f0\.ts,/ })).toBeInTheDocument();
    expect(within(graph).getByRole("button", { name: "접기" })).toBeInTheDocument();
  }, 20000);

  it("follows the app theme (data-theme) in the graph canvas", async () => {
    document.documentElement.setAttribute("data-theme", "dark");
    try {
      stub(run([route]));
      const { container } = renderApp(`${PAGE}?run=r1&view=graph`);
      await screen.findByRole("button", { name: /src\/pay\/routes\.ts,/ }, { timeout: 5000 });
      // The mode is read in an effect after the canvas mounts (and the canvas may re-render):
      // wait for the class on the current element each time instead of asserting right away.
      const flow = () => container.querySelector(".react-flow");
      await waitFor(() => expect(flow()).toHaveClass("dark"), { timeout: 5000 });
      document.documentElement.setAttribute("data-theme", "light");
      await waitFor(() => {
        expect(flow()).toHaveClass("light");
        expect(flow()).not.toHaveClass("dark");
      }, { timeout: 5000 });
    } finally {
      document.documentElement.removeAttribute("data-theme");
    }
  }, 20000);

  it("keeps file names readable instead of shrinking a wide graph to fit", async () => {
    vi.spyOn(HTMLElement.prototype, "offsetWidth", "get").mockReturnValue(500);
    vi.spyOn(HTMLElement.prototype, "offsetHeight", "get").mockReturnValue(420);
    stub(run([route, fetchPay]));
    renderApp(`${PAGE}?run=r1&view=graph`);
    const box = await screen.findByRole("button", { name: /src\/pay\/routes\.ts,/ }, { timeout: 5000 });
    expect(box).toHaveClass("text-sm"); // 파일명 14px(보조 13px) × 최소 배율 ≈ 12px
    const viewport = document.querySelector(".react-flow__viewport") as HTMLElement;
    await waitFor(() => expect(Number(/scale\(([\d.]+)\)/.exec(viewport.style.transform)?.[1])).toBeGreaterThanOrEqual(READABLE_ZOOM));
  }, 20000);
});
