import { useCallback, useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { ApiError, describeError } from "@/src/shared/api/client";
import { t } from "@/src/shared/i18n";
import { useIncludeNoise } from "@/src/shared/lib/noise";
import type { Coverage } from "@/src/shared/ui/CoverageBar";
import { askKeys, streamAsk, type Answer, type AnswerClaim, type AskRequest, type Pack, type StreamEvent } from "./api";

export type Phase = "searching" | "writing" | "verifying" | "reading" | "done";

/** 지금 답을 만드는 질문 하나 — 이벤트 순서대로 채워진다(근거 묶음 → 검증된 주장 → 최종 답). */
export interface LiveTurn {
  question: string;
  prediction?: string;
  phase: Phase;
  threadId?: string;
  turnId?: string;
  pack?: Pack;
  coverage?: Coverage;
  claims: AnswerClaim[];
  answer?: Answer;
  error?: string;
}

function reduce(turn: LiveTurn, e: StreamEvent): LiveTurn {
  const d = e.data;
  switch (e.event) {
    case "status":
      return { ...turn, phase: d.phase as Phase };
    case "pack":
      return { ...turn, pack: d.pack as Pack, coverage: (d.coverage as Coverage | null) ?? undefined, threadId: d.threadId as string, turnId: d.turnId as string };
    case "delta":
      return { ...turn, claims: [...turn.claims, d.claim as AnswerClaim] };
    case "draft":
      // 처음 답: 확인 못 한 것을 코드로 더 읽는 동안 먼저 보인다(검증된 최종 답이 오면 바뀐다)
      return { ...turn, answer: d.answer as Answer };
    case "verified":
      // 근거로 확인 못 한 것을 더 읽어 해소하면 근거 묶음이 늘어난다 — 최종 묶음으로 바꾼다
      return { ...turn, answer: d.answer as Answer, pack: (d.pack as Pack | undefined) ?? turn.pack };
    case "error":
      return { ...turn, error: String(d.message ?? t("ask.error")) };
    case "done":
      return { ...turn, phase: "done", threadId: (d.threadId as string) || turn.threadId };
    default:
      return turn;
  }
}

/**
 * 질문 하나를 흘려 받는다. 끝나면 onDone(threadId) — 대화·목록을 다시 읽게 한다.
 * 서버가 흐름을 열기 전에 거절하면(409 — 다른 창에서 이미 같은 차례를 다시 묻는 중) onRefused(안내 문장)를 부르고 흐르던 차례를 지운다.
 */
export function useAskStream(ws: string, onDone: (threadId: string) => void, onRefused?: (message: string) => void) {
  const client = useQueryClient();
  const noise = useIncludeNoise();
  const [live, setLive] = useState<LiveTurn | null>(null);
  const abort = useRef<AbortController | null>(null);
  const last = useRef<AskRequest | null>(null);
  const done = useRef(onDone);
  done.current = onDone;
  const refused = useRef(onRefused);
  refused.current = onRefused;
  useEffect(() => () => abort.current?.abort(), []);

  const ask = useCallback(async (req: AskRequest) => {
    last.current = req;
    abort.current?.abort();
    const ctl = new AbortController();
    abort.current = ctl;
    let turn: LiveTurn = { question: req.question, prediction: req.prediction, phase: "searching", claims: [] };
    setLive(turn);
    try {
      await streamAsk(ws, req, (e) => {
        turn = reduce(turn, e);
        setLive(turn);
      }, ctl.signal, noise);
    } catch (err) {
      if (ctl.signal.aborted) { return; }
      if (refused.current && err instanceof ApiError && err.status === 409) {
        setLive(null);
        refused.current(describeError(err));
        return;
      }
      turn = { ...turn, phase: "done", error: describeError(err) };
      setLive(turn);
    }
    if (turn.threadId) {
      await client.invalidateQueries({ queryKey: askKeys.threads(ws) });
      await client.invalidateQueries({ queryKey: askKeys.thread(ws, turn.threadId) });
      done.current(turn.threadId);
    }
  }, [noise, client, ws]);

  // 연결이 끊겨 실패한 질문을 같은 요청으로 다시 묻는다(실패한 질문은 저장되지 않았다)
  const retry = useCallback(() => { if (last.current) { void ask(last.current); } }, [ask]);

  return { live, ask, retry, clear: () => setLive(null) };
}
