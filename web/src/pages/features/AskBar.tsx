import { useId, useRef, useState, type FormEvent, type KeyboardEvent } from "react";
import { useLocation, useNavigate } from "react-router-dom";
import { Button } from "@forgen-team/ui";
import { useThreads } from "@/src/pages/ask/api";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn, focusRing } from "@/src/shared/lib/cn";
import { formatTime } from "@/src/shared/lib/format";
import type { Feature } from "./api";

const FEATURES_SHOWN = 6;
const THREADS_SHOWN = 8;

/** 기능이 낱말에 맞나(이름·코드 이름·한 줄·화면 낱말·경로 낱말·화면 이름). */
export function featureMatches(f: Feature, needle: string): boolean {
  return [f.name, f.id, f.line ?? "", ...(f.words ?? []), ...(f.aliases ?? []), ...(f.terms ?? []), ...(f.journeys ?? []).map((j) => j.name)].some((s) => s.toLowerCase().includes(needle));
}

function once<T>(list: T[], key: (x: T) => string): T[] {
  const seen = new Set<string>();
  return list.filter((x) => { const k = key(x); if (seen.has(k)) { return false; } seen.add(k); return true; });
}

/**
 * 맨 위 묻기 창 하나: 누르면 최근 질문이 펼쳐지고, 적는 동안 맞는 기능이 먼저 보인다(묶음과 상관없이).
 * Enter·[묻기] 는 답 화면(`/answers?q=`)에서 바로 묻는다.
 * 폭: 칸(form role=search)은 키트가 768 로 묶고, 바깥 상자도 같은 768(atlas-oneline) — 드롭다운(inset-x-0)이 칸보다 넓어지지 않게(개정 5).
 */
export function AskBar({ ws, features }: { ws: string; features: Feature[] }) {
  const t = useT();
  const navigate = useNavigate();
  // 답 화면에서는 이 창이 새 질문용이다(이어서 묻기는 대화 아래 창) — 자리표시 글로 구분한다
  const answering = useLocation().pathname.startsWith("/answers");
  const threads = useThreads(ws);
  const [q, setQ] = useState("");
  const [open, setOpen] = useState(false);
  const box = useRef<HTMLDivElement>(null);
  const listId = useId();
  const needle = q.trim().toLowerCase();
  // 이름·구역이 같은 기능, 글이 같은 질문은 한 번만(앞 = 많이 쓰는 기능 · 최근 질문)
  const found = needle ? once(features.filter((f) => featureMatches(f, needle)), (f) => `${f.name}\u0000${f.areaName ?? ""}`).slice(0, FEATURES_SHOWN) : [];
  const recent = once((threads.data ?? []).filter((th) => !needle || th.title.toLowerCase().includes(needle)), (th) => th.title.trim()).slice(0, THREADS_SHOWN);
  function submit(event?: FormEvent) {
    event?.preventDefault();
    if (!q.trim()) { return; }
    setOpen(false);
    navigate(`/answers?q=${encodeURIComponent(q.trim())}`);
    setQ("");
  }
  function onKeyDown(e: KeyboardEvent<HTMLInputElement>) {
    if (e.key === "Escape") { setOpen(false); }
  }
  const shown = open && (found.length > 0 || recent.length > 0);
  return (
    <div ref={box} className="atlas-oneline relative min-w-0"
      onBlur={(e) => { if (!box.current?.contains(e.relatedTarget as Node | null)) { setOpen(false); } }}>
      <form role="search" aria-label={t("features.ask.label")} onSubmit={submit} className="flex items-center gap-2">
        <input type="search" value={q} aria-label={t("features.ask.label")} placeholder={answering ? t("features.ask.new_placeholder") : t("features.ask.placeholder")}
          aria-expanded={shown} aria-controls={listId} autoComplete="off"
          onFocus={() => setOpen(true)} onChange={(e) => { setQ(e.target.value); setOpen(true); }} onKeyDown={onKeyDown}
          className={cn("h-10 min-w-0 flex-1 border border-line-strong bg-canvas px-3 text-sm text-fg placeholder:text-fg-muted", focusRing)} />
        <Button type="submit" variant="primary" disabled={!q.trim()}>{t("features.ask.send")}</Button>
      </form>
      {shown ? (
        <div id={listId} className="absolute inset-x-0 top-full z-20 mt-1 max-h-[28rem] overflow-y-auto border border-line bg-canvas-elevated shadow-lg">
          {found.length > 0 ? (
            <section aria-label={t("features.ask.features")} className="py-1">
              <h2 className="px-3 py-1 text-xs font-semibold text-fg-secondary">{t("features.ask.features")}</h2>
              <ul>
                {found.map((f) => (
                  <li key={f.id}>
                    <AppLink to={`/features/${encodeURIComponent(f.id)}`} onClick={() => { setOpen(false); setQ(""); }}
                      className={cn("flex min-w-0 items-baseline gap-2 px-3 py-2 text-sm hover:bg-canvas-hover", focusRing)}>
                      <span className="shrink-0 font-medium text-fg">{f.name}</span>
                      {f.line ? <span className="truncate text-xs text-fg-muted">{f.line}</span> : null}
                    </AppLink>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}
          {recent.length > 0 ? (
            <section aria-label={t("ask.recent")} className={cn("py-1", found.length > 0 && "border-t border-line")}>
              <h2 className="px-3 py-1 text-xs font-semibold text-fg-secondary">{t("ask.recent")}</h2>
              <ul>
                {recent.map((th) => (
                  <li key={th.id}>
                    <AppLink to={`/answers/${encodeURIComponent(th.id)}`} onClick={() => { setOpen(false); setQ(""); }}
                      className={cn("flex min-w-0 items-baseline justify-between gap-3 px-3 py-2 text-sm hover:bg-canvas-hover", focusRing)}>
                      <span className="truncate text-fg">{th.title}</span>
                      <span className="shrink-0 text-xs text-fg-muted">{formatTime(th.lastAt)}</span>
                    </AppLink>
                  </li>
                ))}
              </ul>
            </section>
          ) : null}
        </div>
      ) : null}
    </div>
  );
}
