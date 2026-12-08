import { useSyncExternalStore } from "react";
import { useWorkspaces } from "@/src/shared/api/atlas";
import type { Workspace } from "@/src/shared/api/types";

/** 고른 작업 공간 — 이 브라우저에만 기억한다(저장소가 막혀 있으면 이번 화면에서만). */
const KEY = "atlas.workspace";
let chosen: string | null = initialChoice(globalThis.location?.search ?? "");
const listeners = new Set<() => void>();

/** `atlas init` 은 만든 작업 공간을 `?ws=<id>` 로 연다 — 그것을 고른 것으로 기억한다. */
export function initialChoice(search: string): string | null {
  const fromURL = new URLSearchParams(search).get("ws");
  if (fromURL) {
    remember(fromURL);
    return fromURL;
  }
  return readStored();
}

function readStored(): string | null {
  try {
    return globalThis.localStorage?.getItem(KEY) ?? null;
  } catch (err) {
    console.warn("atlas: cannot read the chosen workspace", err);
    return null;
  }
}

function remember(id: string): void {
  try {
    globalThis.localStorage?.setItem(KEY, id);
  } catch (err) {
    console.warn("atlas: cannot remember the chosen workspace", err);
  }
}

export function chooseWorkspace(id: string): void {
  chosen = id;
  remember(id);
  for (const listener of listeners) { listener(); }
}

function subscribe(listener: () => void) {
  listeners.add(listener);
  return () => { listeners.delete(listener); };
}

export interface CurrentWorkspace {
  /** 지금 작업 공간(고른 것이 없거나 지워졌으면 첫 번째, 하나도 없으면 null) */
  workspace: Workspace | null;
  list: Workspace[];
  isLoading: boolean;
  /** 처음 읽기에 실패했을 때만 — 이미 읽은 목록이 있으면 다시 읽다 실패해도 그 목록을 계속 쓴다(페이지가 오류 화면으로 바뀌며 스크롤이 맨 위로 튀지 않게). */
  error: unknown;
  refetch: () => void;
}

export function useCurrentWorkspace(): CurrentWorkspace {
  const id = useSyncExternalStore(subscribe, () => chosen, () => chosen);
  const query = useWorkspaces();
  const list = query.data ?? [];
  const workspace = list.find((w) => w.id === id) ?? list[0] ?? null;
  return { workspace, list, isLoading: query.isLoading, error: query.data ? null : query.error, refetch: () => void query.refetch() };
}
