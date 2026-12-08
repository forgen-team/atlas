import { fireEvent, screen, waitFor } from "@testing-library/react";
import { afterEach, describe, expect, it } from "vitest";
import { stubApi, WS } from "@/src/pages/knowledge/__tests__/fixtures";
import { setLang } from "@/src/shared/i18n";
import { renderApp } from "@/src/test/api";

const VIEW = {
  settings: { excludePaths: ["legacy", "*.snap"], repoRoles: { s1: "doc" } },
  repos: [{ sourceId: "s1", source: "docs-repo", role: "doc", auto: "doc", set: true, files: { doc: 10 } }],
  rules: [],
};

function routes(mode: object, extra: Record<string, unknown> = {}) {
  return { "GET /v1/mode": mode, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/workspaces/ws1/noise": VIEW, ...extra } as Record<string, object>;
}

afterEach(() => { window.localStorage.removeItem("atlas.includeNoise"); });

describe("settings › 노이즈 빼기", () => {
  it("turns the browser-wide switch on and off", async () => {
    stubApi(routes({ mode: "standalone" }));
    renderApp("/settings/noise");
    const sw = await screen.findByRole("switch", { name: "테스트·생성 파일도 보이기" });
    expect(sw).not.toBeChecked();
    fireEvent.click(sw);
    await waitFor(() => expect(window.localStorage.getItem("atlas.includeNoise")).toBe("1"));
    fireEvent.click(sw);
    await waitFor(() => expect(window.localStorage.getItem("atlas.includeNoise")).toBeNull());
  });

  it("says where the switch applies: the business-area map does not change (QA-03)", async () => {
    stubApi(routes({ mode: "standalone" }));
    renderApp("/settings/noise");
    await screen.findByRole("switch", { name: "테스트·생성 파일도 보이기" });
    expect(screen.getByText("여정·코드·묻기에 적용돼요. 업무 영역 지도는 바뀌지 않아요.")).toBeInTheDocument();
  });

  it("says the same in English", async () => {
    setLang("en");
    stubApi(routes({ mode: "standalone" }));
    renderApp("/settings/noise");
    await screen.findByRole("switch", { name: "Show test and generated files too" });
    expect(screen.getByText("Applies to journeys, code and Ask. The business-area map does not change.")).toBeInTheDocument();
  });

  it("saves the extra paths and keeps the repo roles (standalone)", async () => {
    const calls = stubApi(routes({ mode: "standalone" }, { "PUT /v1/workspaces/ws1/noise": VIEW }));
    renderApp("/settings/noise");
    const paths = await screen.findByRole("textbox", { name: "더 뺄 경로" });
    fireEvent.change(paths, { target: { value: "legacy\n src/old/ \n" } });
    fireEvent.click(screen.getByRole("button", { name: "저장" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ excludePaths: ["legacy", "src/old/"], repoRoles: { s1: "doc" } }));
  });

  it("shows the values read-only with the reason on the server copy (W)", async () => {
    stubApi(routes({ mode: "witems", readOnly: true }));
    renderApp("/settings/noise");
    const paths = await screen.findByRole("textbox", { name: "더 뺄 경로" });
    expect(paths).toHaveAttribute("readonly");
    expect(paths).toHaveValue("legacy\n*.snap");
    expect(screen.getByRole("note")).toHaveTextContent("맥에서 바꾸면 다음 사본에 반영돼요");
    expect(screen.queryByRole("button", { name: "저장" })).toBeNull();
    expect(screen.getByRole("switch", { name: "테스트·생성 파일도 보이기" })).toBeInTheDocument();
  });
});
