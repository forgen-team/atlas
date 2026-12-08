/**
 * Where this UI runs: the standalone app (same origin as the Go server, /v1) or
 * inside the Witems shell as a Module Federation app (src/witems/mount.tsx sets it).
 * Same shape as punisher's runtime: in Witems the API is /apps-api/atlas/v1,
 * overlays render in the shell's Shadow DOM portal, and title/actions/commands/badges go to the shell.
 */
export interface WitemsRuntime {
  /** ctx.basePath, e.g. "/apps/atlas" */
  basePath: string;
  /** ctx.apiBase, e.g. "/apps-api/atlas/" */
  apiBase: string;
  /** element inside the app's Shadow DOM for popovers, sheets and toasts */
  portal: HTMLElement;
  setTitle(title: string | null): void;
  /** undefined when the shell predates it */
  setActions?: (actions: ShellAction[] | null) => void;
  /** undefined when the shell predates it */
  setCommands?: (commands: ShellCommand[] | null) => void;
  setBadges?: (badges: Record<string, number>) => void;
  /** 화면 본문 폭(ui Page width 이름 + "today"; "split" 은 2026-12-02 셸부터). undefined when the shell predates it */
  setPageWidth?: (width: "narrow" | "default" | "wide" | "split" | "full" | "reading" | "today" | null) => void;
}

/** Same shape as the contract's AppCommand (witems/contract.ts). */
export interface ShellCommand {
  id: string;
  label: string;
  group?: string;
  keywords?: string[];
  href?: string;
  onSelect?: () => void;
  shortcut?: string;
}

/** Same shape as the contract's AppAction (witems/contract.ts) — kept here so shared code doesn't import the mount. */
export interface ShellAction {
  id: string;
  label: string;
  icon?: string;
  href?: string;
  onSelect?: () => void;
  kind?: "default" | "settings" | "more";
  danger?: boolean;
}

let runtime: WitemsRuntime | null = null;

export function setWitemsRuntime(next: WitemsRuntime | null): void {
  runtime = next;
}

/** Always false in the public build (__WITEMS__ off), so Witems-only branches are compiled out. */
export function isWitems(): boolean {
  return __WITEMS__ && runtime !== null;
}

export function witemsRuntime(): WitemsRuntime | null {
  return __WITEMS__ ? runtime : null;
}

/** Does the shell draw page actions (ctx.setActions)? Standalone and older shells: false. */
export function shellHasActions(): boolean {
  return typeof runtime?.setActions === "function";
}

/** Does the shell take ⌘K commands (ctx.setCommands)? Then the shell owns ⌘K and the app must not bind it. */
export function shellHasCommands(): boolean {
  return typeof runtime?.setCommands === "function";
}

/** API base without a trailing slash: "/v1" standalone, "/apps-api/atlas/v1" in Witems. */
export function apiBase(): string {
  return runtime ? `${runtime.apiBase.replace(/\/+$/, "")}/v1` : "/v1";
}

/** Target for createPortal: document.body standalone, the Shadow DOM portal in Witems. */
export function portalRoot(): HTMLElement {
  return runtime?.portal ?? document.body;
}
