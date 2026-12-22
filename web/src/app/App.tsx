import { useState, type ReactElement, type ReactNode } from "react";
import { QueryClient, QueryClientProvider } from "@tanstack/react-query";
import { BrowserRouter, Route, Routes } from "react-router-dom";
import { shouldRetry } from "@/src/shared/api/client";
import { LangProvider } from "@/src/shared/i18n";
import { AskPage } from "@/src/pages/ask/AskPage";
import { ChangePage } from "@/src/pages/changes/ChangePage";
import { ChangesPage } from "@/src/pages/changes/ChangesPage";
import { FeaturePage } from "@/src/pages/features/FeaturePage";
import { HomePage } from "@/src/pages/features/HomePage";
import { FeatureMapPage } from "@/src/pages/features/map/FeatureMapPage";
import { Workbench } from "@/src/pages/features/Workbench";
import { ImpactPage } from "@/src/pages/impact/ImpactPage";
import { RunPage } from "@/src/pages/impact/RunPage";
import { ThreadPage } from "@/src/pages/impact/ThreadPage";
import { NotFoundPage } from "@/src/pages/NotFoundPage";
import { EvalPage } from "@/src/pages/ops/EvalPage";
import { AiPage } from "@/src/pages/settings/AiPage";
import { CollectPage } from "@/src/pages/settings/collect/CollectPage";
import { WorkspaceCollectPage } from "@/src/pages/settings/collect/WorkspaceCollectPage";
import { ExportPage } from "@/src/pages/settings/ExportPage";
import { NoisePage } from "@/src/pages/settings/NoisePage";
import { UsersPage } from "@/src/pages/settings/UsersPage";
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

/** 없앤 화면(옛 지도의 하위 주소·지식·오늘)과 그 전의 옛 주소 — `/map` 자체는 기능 지도(2026-12-17) — LegacyRedirect 가 기능 페이지나 기능 목록으로 넘긴다. */
const LEGACY_PATHS = ["ask", "ask/*", "map/*", "knowledge", "knowledge/*", "today", "today/*", "code", "code/*", "flow", "cards", "review", "sources", "settings/eval"];

/**
 * The screens under a shell (AppShell standalone, WitemsShell inside Witems) — 시안 v2.
 * 섹션 1: 기능·묻기 한 화면(Workbench — 기능 목록 `/`, 기능 페이지 `/features/:id`, 답 `/answers/:id`)과 기능 지도 `/map`(묶음 칸·묻기 창 없이 지도 폭을 다 쓴다).
 * 섹션 2: 변경 영향(질문·최근 질문 `/impact`, 스레드 `/impact/threads/:id`, 결과 `/impact/runs/:id` — 2026-12-09 오너: 자연어로 묻는 변경 영향).
 * 섹션 3: 변경 기록(왼쪽 날짜 목록 + 오른쪽 기록 하나 — `/changes` 는 가장 최근 기록, `/changes/:id` 는 고른 기록. 2026-12-17 오너: 기준 브랜치의 변경 기록).
 * 설정 `/settings/…`, 운영 `/ops/eval`(메뉴 밖, 사내판만 — 공개판엔 없다).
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
        <Route path="map" element={<FeatureMapPage />} />
        <Route path="impact" element={<ImpactPage />} />
        <Route path="impact/threads/:id" element={<ThreadPage />} />
        <Route path="impact/runs/:id" element={<RunPage />} />
        <Route path="changes" element={<ChangesPage />}>
          <Route index element={<ChangePage />} />
          <Route path=":id" element={<ChangePage />} />
        </Route>
        <Route path="settings" element={<SettingsPage />} />
        <Route path="settings/collect" element={<CollectPage />} />
        <Route path="settings/collect/:ws" element={<WorkspaceCollectPage />} />
        <Route path="settings/noise" element={<NoisePage />} />
        <Route path="settings/users" element={<UsersPage />} />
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
