import { fireEvent, render, screen } from "@testing-library/react";
import { describe, expect, it } from "vitest";
import { CoverageBar, type Coverage } from "../CoverageBar";

const coverage: Coverage = {
  repos: [
    { name: "internal-erp-backend", commit: "c2e4bcc", committedAt: "2026-04-08T10:00:00+09:00", syncedAt: "2026-11-20T03:00:00.000Z" },
    { name: "internal-erp-frontend", commit: "1234567", committedAt: "2026-12-09T10:00:00+09:00", syncedAt: "2026-12-09T03:00:00.000Z" },
    { name: "internal-erp-auth", commit: "89abcde", committedAt: "2026-12-08T10:00:00+09:00" },
  ],
  unseen: [{ repo: "internal-erp-backend", path: "utilities", name: "internal-erp-utilities" }],
  oldest: "2026-11-20T03:00:00.000Z",
  stale: true,
};

describe("CoverageBar", () => {
  it("puts the unindexed submodule first, then the oldest repository and the rest as a count, and expands to the lists", () => {
    render(<CoverageBar coverage={coverage} />);
    expect(screen.getByRole("region", { name: "이 답이 본 코드" })).toBeInTheDocument();
    const line = screen.getByRole("button", { expanded: false });
    expect(line).toHaveTextContent("색인 안 된 서브모듈: internal-erp-utilities · 본 코드: internal-erp-backend 2026-11-20 기준 외 2개");
    expect(line).toHaveTextContent("오래됨");
    expect(line).toHaveClass("text-warning");
    expect(screen.queryByRole("list", { name: "본 저장소" })).toBeNull();

    fireEvent.click(line);
    expect(line).toHaveAttribute("aria-expanded", "true");
    const repos = screen.getByRole("list", { name: "본 저장소" });
    expect(repos.querySelectorAll("li")).toHaveLength(3);
    expect(repos).toHaveTextContent("@c2e4bcc");
    expect(screen.getByRole("list", { name: "색인 안 된 서브모듈" })).toHaveTextContent("internal-erp-backend/utilities");
  });

  it("shows the commit date of a repository never checked against origin (an earlier answer's code)", () => {
    const old: Coverage = {
      repos: [{ name: "internal-erp-backend", commit: "c2e4bcc", committedAt: "2026-04-08T10:00:00+09:00" }, coverage.repos[1]],
      unseen: [], stale: true,
    };
    render(<CoverageBar coverage={old} />);
    const line = screen.getByRole("button", { expanded: false });
    expect(line).toHaveTextContent("본 코드: internal-erp-backend 2026-04-08 외 1개");
    expect(line).not.toHaveTextContent("기준");
    expect(line).toHaveTextContent("오래됨");
  });

  it("names three unindexed submodules on the line and counts the rest; the list keeps all", () => {
    const unseen = ["a", "b", "c", "d", "e"].map((n) => ({ repo: "specs", path: `repos/${n}`, name: n }));
    render(<CoverageBar coverage={{ ...coverage, unseen, stale: false }} />);
    const line = screen.getByRole("button", { expanded: false });
    expect(line).toHaveTextContent("색인 안 된 서브모듈: a, b, c 외 2개 ·");
    fireEvent.click(line);
    expect(screen.getByRole("list", { name: "색인 안 된 서브모듈" }).querySelectorAll("li")).toHaveLength(5);
  });

  it("is plain when fresh with nothing unindexed, and absent without coverage", () => {
    const { rerender } = render(<CoverageBar coverage={{ repos: [{ name: "auth", commit: "a1b2c3d" }], unseen: null, stale: false }} />);
    const line = screen.getByRole("button");
    expect(line).toHaveTextContent("본 코드: auth @a1b2c3d");
    expect(line).not.toHaveTextContent("색인 안 된 서브모듈");
    expect(line).not.toHaveTextContent("오래됨");
    expect(line).not.toHaveClass("text-warning");
    rerender(<CoverageBar coverage={undefined} />);
    expect(screen.queryByRole("button")).toBeNull();
  });
});
