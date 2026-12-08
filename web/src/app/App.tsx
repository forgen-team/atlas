import { useState, type ReactElement, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import { shouldRetry } from "@/src/shared/api/client";
import { LangProvider } from "@/src/shared/i18n";
import { AskPage } from "@/src/pages/ask/AskPage";
import { FeaturePage } from "@/src/pages/features/FeaturePage";
import { HomePage } from "@/src/pages/features/HomePage";
import { Workbench } from "@/src/pages/features/Workbench";
import { NotFoundPage } from "@/src/pages/NotFoundPage";
import { EvalPage } from "@/src/pages/ops/EvalPage";
import { AiPage } from "@/src/pages/settings/AiPage";
import { CollectPage } from "@/src/pages/settings/collect/CollectPage";
import { WorkspaceCollectPage } from "@/src/pages/settings/collect/WorkspaceCollectPage";
import { ExportPage } from "@/src/pages/settings/ExportPage";
import { NoisePage } from "@/src/pages/settings/NoisePage";
import { SettingsPage } from "@/src/pages/settings/SettingsPage";
import { AppShell } from "./AppShell";
import { LegacyRedirect } from "./LegacyRedirect";
import { UIProviders } from "./UIProviders";

export function createQueryClient(): QueryClient {
  return new QueryClient({
    defaultOptions: {
      queries: { staleTime: 30_000, gcTime: 300_000, refetchOnWindowFocus: false, retry: shouldRetry },
      mutations: { retry: false },
    },
  });
}

/** Query client — shared by the standalone app and the Witems mount. */
export function AppProviders({ children, client }: { children: ReactNode; client?: QueryClient }) {
  const [queryClient] = useState(() => client ?? createQueryClient());
  return <QueryClientProvider client={queryClient}>{children}</QueryClientProvider>;
}

/** 없앤 화면(지도·지식·오늘)과 그 전의 옛 주소 — LegacyRedirect 가 기능 페이지나 기능 목록으로 넘긴다. */
const LEGACY_PATHS = ["ask", "ask/*", "map", "map/*", "knowledge", "knowledge/*", "today", "today/*", "code", "code/*", "flow", "impact", "cards", "review", "sources", "settings/eval"];

/**
 * The screens under a shell (AppShell standalone, WitemsShell inside Witems) — 시안 v2.
 * 섹션 1: 기능·묻기 한 화면(Workbench — 기능 목록 `/`, 기능 페이지 `/features/:id`, 답 `/answers/:id`). 설정 `/settings/…`, 운영 `/ops/eval`(메뉴 밖, 사내판만 — 공개판엔 없다).
 */
export function AppRoutes({ shell }: { shell: ReactElement }) {
  return (
    <Routes>
      <Route element={shell}>
        <Route element={<Workbench />}>
          <Route index element={<HomePage />} />
          <Route path="features/:id" element={<FeaturePage />} />
          <Route path="answers" element={<AskPage />} />
          <Route path="answers/:threadId" element={<AskPage />} />
        </Route>
        <Route path="settings" element={<SettingsPage />} />
        <Route path="settings/collect" element={<CollectPage />} />
        <Route path="settings/collect/:ws" element={<WorkspaceCollectPage />} />
        <Route path="settings/noise" element={<NoisePage />} />
        <Route path="settings/ai" element={<AiPage />} />
        {__PUNISHER__ ? <Route path="settings/export" element={<ExportPage />} /> : null}
        {__WITEMS__ ? <Route path="ops/eval" element={<EvalPage />} /> : null}
        {LEGACY_PATHS.map((path) => (
          <Route key={path} path={path} element={<LegacyRedirect />} />
        ))}
        <Route path="*" element={<NotFoundPage />} />
      </Route>
    </Routes>
  );
}

export function App() {
  return (
    <AppProviders>
      <LangProvider>
        <BrowserRouter>
          <UIProviders>
            <AppRoutes shell={<AppShell />} />
          </UIProviders>
        </BrowserRouter>
      </LangProvider>
    </AppProviders>
  );
}
