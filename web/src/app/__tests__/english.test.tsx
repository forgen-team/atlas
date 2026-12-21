import { fireEvent, screen, within } from "@testing-library/react";
import { beforeEach, describe, expect, it } from "vitest";
import { setLang } from "@/src/shared/i18n";
import { formatAsOf, formatDateTime } from "@/src/shared/lib/format";
import { KIND_LABELS, policyCountLabel, STATUS_LABELS } from "@/src/shared/lib/knowledge-labels";
import { mockApi, renderApp } from "@/src/test/api";
import { buildCommands } from "@/src/app/commands";
import { tabTitle, titleFor } from "../sections";

const tabs = () => within(screen.getByRole("navigation", { name: "atlas sections" }));

describe("English screen", () => {
  beforeEach(() => { setLang("en"); });

  it("shell: sections, settings, empty state and not-found speak English", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    const first = renderApp("/");
    expect(screen.getByRole("heading", { level: 1, name: "Features" })).toBeInTheDocument();
    expect(tabs().getAllByRole("link").map((l) => l.textContent)).toEqual(["Features", "Change impact", "Changes"]);
    expect(screen.getByRole("link", { name: "atlas settings" })).toHaveAttribute("href", "/settings");

    fireEvent.click(screen.getByRole("link", { name: "atlas settings" }));
    expect(await screen.findByRole("heading", { level: 1, name: "atlas settings" })).toBeInTheDocument();
    fireEvent.click(tabs().getByRole("link", { name: "Features" }));
    expect(await screen.findByRole("heading", { level: 1, name: "Features" })).toBeInTheDocument();
    first.unmount();

    // an answer with no workspace yet: the shared empty state, in English
    mockApi({ "GET /v1/workspaces": { workspaces: [] }, "GET /v1/today-cards?detail=1": [] });
    renderApp("/answers/t1");
    expect(await screen.findByText("Nothing collected yet")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Continue first-time setup" })).toHaveAttribute("href", "/");
  });

  it("not-found screen and titles", async () => {
    mockApi({ "GET /v1/workspaces": { workspaces: [] } });
    renderApp("/no-such-screen");
    expect(await screen.findByText("This screen doesn't exist")).toBeInTheDocument();
    expect(screen.getByRole("link", { name: "Go to features" })).toHaveAttribute("href", "/");
    expect(titleFor("/")).toBe("Features");
    expect(titleFor("/features/orders")).toBe("Features");
    // answers live in the features screen (결정 17); the old ask address has no title of its own
    expect(titleFor("/answers/t1")).toBe("Features");
    expect(titleFor("/ask")).toBe("Not found");
    // 없앤 화면은 제목이 없다(주소는 옛 주소 넘김이 받는다)
    expect(titleFor("/map")).toBe("Feature map");
    expect(titleFor("/knowledge")).toBe("Not found");
    expect(titleFor("/settings/collect")).toBe("Collect");
    expect(titleFor("/ops/eval")).toBe("Evaluation");
    // 설정 허브 제목은 /settings 에서만 — 없는 하위 경로는 "Not found"(r4 B3 S26: 공개판 /settings/export 가 "atlas settings")
    expect(titleFor("/settings")).toBe("atlas settings");
    // the tab says atlas once, not "atlas settings · atlas" (oss-r5 S3)
    expect(tabTitle(titleFor("/settings"))).toBe("atlas settings");
    expect(tabTitle("Set up business areas")).toBe("Set up business areas · atlas");
    expect(titleFor("/settings/no-such")).toBe("Not found");
  });

  it("shared helpers: dates, labels and ⌘K commands follow the screen language", () => {
    const now = new Date(2026, 10, 27, 15, 0, 0);
    expect(formatAsOf(new Date(2026, 10, 27, 14, 59, 30).toISOString(), now)).toBe("Just now");
    expect(formatAsOf(new Date(2026, 10, 26, 23, 10).toISOString(), now)).toBe("Yesterday 11:10 PM");
    expect(formatAsOf(new Date(2026, 10, 25, 9, 0).toISOString(), now)).toBe("Nov 25");
    expect(formatDateTime("2026-11-27T10:07:00Z", new Date("2026-11-30T00:00:00Z"))).toBe("Nov 27 19:07");
    expect(formatDateTime("2025-11-27T10:07:00Z", new Date("2026-11-30T00:00:00Z"))).toBe("Nov 27, 2025 19:07");
    expect(KIND_LABELS.policy).toBe("Policy");
    expect(STATUS_LABELS.needs_recheck).toBe("Evidence changed");
    expect(policyCountLabel(5, 2)).toBe("5 rules (2 confirmed · 3 not reviewed)");
    const commands = buildCommands(() => {});
    expect(commands.find((c) => c.id === "ask")).toBeUndefined();
    expect(commands.find((c) => c.id === "settings")).toMatchObject({ label: "atlas settings", href: "/settings" });
    expect(commands.find((c) => c.id === "features")).toMatchObject({ label: "Features", href: "/" });
    expect(buildCommands(undefined, [{ id: "orders", label: "Orders" }]).at(-1)).toMatchObject({ id: "feature:orders", group: "Features", href: "/features/orders" });
    expect(commands.find((c) => c.id === "sync")?.keywords).toContain("sync");

    // the same tables read Korean again once the language switches back
    setLang("ko");
    expect(KIND_LABELS.policy).toBe("정책");
    expect(formatAsOf(new Date(2026, 10, 25, 9, 0).toISOString(), now)).toBe("11월 25일");
  });
});
