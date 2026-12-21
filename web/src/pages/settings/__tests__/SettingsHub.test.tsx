import { screen, within } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { stubApi } from "@/src/pages/knowledge/__tests__/fixtures";
import { renderApp } from "@/src/test/api";

describe("settings hub", () => {
  it("lists the five settings rows and no eval link", async () => {
    stubApi({ "GET /v1/mode": { mode: "standalone" }, "GET /v1/workspaces": { workspaces: [] } });
    renderApp("/settings");
    const list = await screen.findByRole("list", { name: "설정 항목" });
    const links = within(list).getAllByRole("link");
    expect(links.map((a) => a.getAttribute("href"))).toEqual(["/settings/collect", "/settings/noise", "/settings/users", "/settings/ai", "/settings/export"]);
    expect(within(list).getByText("수집")).toBeInTheDocument();
    expect(within(list).getByText("복습으로 보내기")).toBeInTheDocument();
    expect(screen.queryByRole("link", { name: /평가/ })).toBeNull();
    expect(screen.queryByText(/의 설정이에요/)).toBeNull();
  });
});
