import type { ReactNode } from "react";
import { QueryClient } from "@tanstack/react-query";
import { render } from "@testing-library/react";
import { MemoryRouter } from "react-router-dom";
import { vi } from "vitest";
import { AppProviders, AppRoutes } from "@/src/app/App";
import { AppShell } from "@/src/app/AppShell";
import { UIProviders } from "@/src/app/UIProviders";

export interface Call {
  method: string;
  url: string;
  body: unknown;
}

type ReplyFn = (call: Call) => { status?: number; body?: unknown };
/** 객체 = 200 본문, 함수 = {status, body} 를 돌려준다. */
type Reply = ReplyFn | object;

/** fetch 모의: "METHOD /v1/path" → 응답 본문(또는 call 을 받아 {status, body} 를 돌려주는 함수). 없는 경로는 404. */
export function mockApi(routes: Record<string, Reply>): Call[] {
  const calls: Call[] = [];
  vi.stubGlobal("fetch", vi.fn(async (input: RequestInfo | URL, init?: RequestInit) => {
    const call: Call = { method: init?.method ?? "GET", url: String(input), body: init?.body ? JSON.parse(String(init.body)) : undefined };
    calls.push(call);
    const reply = routes[`${call.method} ${call.url}`];
    if (reply === undefined) { return new Response(JSON.stringify({ error: "not found" }), { status: 404 }); }
    const { status = 200, body } = typeof reply === "function" ? (reply as ReplyFn)(call) : { body: reply };
    return new Response(JSON.stringify(body ?? null), { status, headers: { "Content-Type": "application/json" } });
  }));
  return calls;
}

export function testClient(): QueryClient {
  return new QueryClient({ defaultOptions: { queries: { retry: false }, mutations: { retry: false } } });
}

/** 단독판 셸 안에서 path 를 그린다. client 를 주면 테스트가 다시 읽기(refetch)를 직접 일으킬 수 있다. */
export function renderApp(path: string, extra?: ReactNode, client: QueryClient = testClient()) {
  return render(
    <AppProviders client={client}>
      <MemoryRouter initialEntries={[path]}>
        <UIProviders>
          <AppRoutes shell={<AppShell />} />
          {extra}
        </UIProviders>
      </MemoryRouter>
    </AppProviders>,
  );
}
