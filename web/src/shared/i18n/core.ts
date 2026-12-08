import { dictionaries, type MessageKey } from "./dict";
import type { Entry } from "./define";

/**
 * Screen language and dictionary lookup (no library). The server decides the language
 * (GET /v1/version `lang` = the CLI rule: --lang > ATLAS_LANG > LC_ALL > LC_MESSAGES > LANG > English).
 * Before it answers, the first paint guesses from the last value (localStorage) or the browser language.
 * React components use useT() (re-render when the language changes); helpers outside components use t().
 */
export type Lang = "en" | "ko";

export type Params = Record<string, string | number>;

const STORE_KEY = "atlas.lang";

export function toLang(value: string | null | undefined): Lang | null {
  if (!value) { return null; }
  return value.trim().toLowerCase().startsWith("ko") ? "ko" : "en";
}

function stored(): Lang | null {
  try {
    const v = window.localStorage.getItem(STORE_KEY);
    return v === "en" || v === "ko" ? v : null;
  } catch {
    return null; // no storage in this window — guess only
  }
}

/** First-paint language: last server language → fallback → browser language → English. */
export function guessLang(fallback?: Lang): Lang {
  return stored() ?? fallback ?? toLang(typeof navigator === "undefined" ? null : navigator.language) ?? "en";
}

let current: Lang = guessLang();
const listeners = new Set<() => void>();

export function getLang(): Lang {
  return current;
}

/** Switch the language (no-op when the same) and remember it for the next first paint. */
export function setLang(lang: Lang): void {
  try {
    window.localStorage.setItem(STORE_KEY, lang);
  } catch {
    // cannot remember — the next load guesses again
  }
  if (lang === current) { return; }
  current = lang;
  for (const fn of listeners) { fn(); }
}

/**
 * Keep <html lang> on the screen language (screen readers, hyphenation, fonts). Only the standalone
 * page calls it — inside the Witems shell the document belongs to the shell.
 */
export function syncDocumentLang(doc: Document = document): () => void {
  const apply = () => { doc.documentElement.lang = current; };
  apply();
  return subscribeLang(apply);
}

export function subscribeLang(fn: () => void): () => void {
  listeners.add(fn);
  return () => { listeners.delete(fn); };
}

function pick(entry: Entry, params?: Params): string {
  if (typeof entry === "string") { return entry; }
  return Number(params?.count) === 1 ? entry.one : entry.other;
}

/** Fill {name} with params; a missing value leaves the placeholder. */
export function fill(text: string, params?: Params): string {
  if (!params) { return text; }
  return text.replace(/\{(\w+)\}/g, (whole, name: string) => (params[name] === undefined ? whole : String(params[name])));
}

/** Is this a dictionary key (for keys typed as plain strings, such as server codes). */
export function hasKey(key: string): key is MessageKey {
  return Object.prototype.hasOwnProperty.call(dictionaries.en, key);
}

/** The text in lang; English when ko lacks it, the key itself when both lack it. */
export function tIn(lang: Lang, key: MessageKey, params?: Params): string {
  const entry = (dictionaries[lang] as Record<string, Entry>)[key] ?? (dictionaries.en as Record<string, Entry>)[key];
  return entry === undefined ? key : fill(pick(entry, params), params);
}

/** The text in the current language. */
export function t(key: MessageKey, params?: Params): string {
  return tIn(current, key, params);
}
