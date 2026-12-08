import { fireEvent, render, screen } from "@testing-library/react";
import { Link, MemoryRouter, Outlet, Route, Routes, useLocation } from "react-router-dom";
import { afterEach, describe, expect, it, vi } from "vitest";
import { UIProviders } from "@/src/app/UIProviders";
import { RouteErrorBoundary } from "../RouteErrorBoundary";

function Boom(): never {
  throw new Error("boom");
}

/** 셸과 같은 모양: 메뉴는 경계 밖, 본문(Outlet)만 경계 안. */
function Shell() {
  const { pathname } = useLocation();
  return (
    <div>
      <nav><Link to="/ok">다른 화면</Link></nav>
      <RouteErrorBoundary resetKey={pathname}><Outlet /></RouteErrorBoundary>
    </div>
  );
}

afterEach(() => { vi.restoreAllMocks(); });

describe("RouteErrorBoundary", () => {
  it("keeps the shell when a screen throws, and the next screen draws", () => {
    vi.spyOn(console, "error").mockImplementation(() => {});
    render(
      <MemoryRouter initialEntries={["/boom"]}>
        <UIProviders>
          <Routes>
            <Route element={<Shell />}>
              <Route path="boom" element={<Boom />} />
              <Route path="ok" element={<p>괜찮은 화면</p>} />
            </Route>
          </Routes>
        </UIProviders>
      </MemoryRouter>,
    );
    expect(screen.getByText("이 화면을 그리지 못했어요")).toBeInTheDocument();
    fireEvent.click(screen.getByRole("link", { name: "다른 화면" }));
    expect(screen.getByText("괜찮은 화면")).toBeInTheDocument();
    expect(screen.queryByText("이 화면을 그리지 못했어요")).toBeNull();
  });
});
