import { useCallback, useEffect, useSyncExternalStore, type ReactNode } from "react";
import { useQuery } from "@tanstack/react-query";
import { apiFetch } from "@/src/shared/api/client";
import { getLang, setLang, subscribeLang, tIn, toLang, type Lang, type Params } from "./core";
import type { MessageKey } from "./dict";

/** The screen language now; re-renders this component when it changes. */
export function useLang(): Lang {
  return useSyncExternalStore(subscribeLang, getLang, getLang);
}

/** t for components — a new function when the language changes (fit for useMemo deps). */
export function useT(): (key: MessageKey, params?: Params) => string {
  const lang = useLang();
  return useCallback((key: MessageKey, params?: Params) => tIn(lang, key, params), [lang]);
}

interface VersionInfo { name: string; version: string; lang?: string }

/**
 * Follow the server language: GET /v1/version `lang` (the CLI language rule) sets the screen language,
 * so CLI, API errors, AI output and screens speak one language. An older server without lang keeps the guess.
 */
const versionQuery = { queryKey: ["version"], queryFn: () => apiFetch<VersionInfo>("/version"), staleTime: Infinity, retry: false } as const;

/**
 * 서버 언어를 알았는지(GET /version 이 끝났는지 — 실패해도 끝난 것). 셸에 넘기는 글자(제목)는 이것이 true 일 때만 보낸다:
 * 먼저 짐작한 언어로 보냈다가 서버 언어로 다시 보내면 셸 제목이 "묻기 → Ask" 로 뒤바뀐다.
 */
export function useLangSettled(): boolean {
  const { isPending, data } = useQuery(versionQuery);
  const lang = useLang();
  const server = toLang(data?.lang);
  // 응답이 와도 setLang 은 LangProvider effect(자식 effect 뒤)에서 돈다 — 실제로 바뀐 뒤에야 끝난 것으로 본다
  return !isPending && (!server || server === lang);
}

export function LangProvider({ children }: { children: ReactNode }) {
  const { data } = useQuery(versionQuery);
  const serverLang = toLang(data?.lang);
  useEffect(() => {
    if (serverLang) { setLang(serverLang); }
  }, [serverLang]);
  return <>{children}</>;
}
