import { fireEvent, screen, waitFor } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { stubApi, WS } from "@/src/pages/knowledge/__tests__/fixtures";
import { renderApp } from "@/src/test/api";

const SETTINGS = { punisherUrl: "http://127.0.0.1:4710", includeDecision: false, atlasUrl: "" };

function routes(mode: object, extra: Record<string, unknown> = {}) {
  return { "GET /v1/mode": mode, "GET /v1/workspaces": { workspaces: [WS] }, "GET /v1/workspaces/ws1/export/settings": SETTINGS, ...extra } as Record<string, object>;
}

describe("settings › 복습으로 보내기", () => {
  it("saves the punisher settings and sends the confirmed cards (standalone)", async () => {
    const calls = stubApi(routes({ mode: "standalone" }, {
      "PUT /v1/workspaces/ws1/export/settings": (call: { body: unknown }) => ({ body: call.body }),
      "POST /v1/workspaces/ws1/export/punisher": { sent: 9, unchanged: 1, staleSynced: 0, failed: null },
    }));
    renderApp("/settings/export");
    fireEvent.click(await screen.findByRole("checkbox", { name: "결정 이유 카드도 보내기" }));
    expect(screen.getByLabelText("punisher 주소")).toHaveAttribute("placeholder", "http://127.0.0.1:4710");
    fireEvent.click(screen.getByRole("button", { name: "저장" }));
    await waitFor(() => expect(calls.find((c) => c.method === "PUT")?.body).toEqual({ ...SETTINGS, includeDecision: true }));
    fireEvent.click(screen.getByRole("button", { name: "확인된 카드 지금 보내기" }));
    expect(await screen.findByText(/확인된 카드 9개를 보냈어요/)).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "CSV 내보내기" }).getAttribute("href")).toContain("format=csv");
  });

  it("shows read-only fields with the reason on the server copy (W)", async () => {
    stubApi(routes({ mode: "witems", readOnly: true }));
    renderApp("/settings/export");
    const url = await screen.findByLabelText("punisher 주소");
    expect(url).toHaveAttribute("readonly");
    expect(url).toHaveValue(SETTINGS.punisherUrl);
    expect(url).not.toHaveAttribute("placeholder");
    expect(screen.getByLabelText("atlas 주소(카드 링크용)")).not.toHaveAttribute("placeholder");
    expect(screen.getByRole("checkbox", { name: "결정 이유 카드도 보내기" })).toBeDisabled();
    expect(screen.getByRole("note")).toHaveTextContent("맥에서 바꾸면 다음 사본에 반영돼요");
    expect(screen.queryByRole("button", { name: "저장" })).toBeNull();
    expect(screen.queryByRole("button", { name: "확인된 카드 지금 보내기" })).toBeNull();
    expect(screen.getByRole("link", { name: "JSON 내보내기" })).toBeInTheDocument();
  });
});
