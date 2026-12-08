import { useCallback, useEffect, useRef, useState } from "react";
import { useQueryClient } from "@tanstack/react-query";
import { describeError } from "@/src/shared/api/client";
import { t } from "@/src/shared/i18n";
import { useIncludeNoise } from "@/src/shared/lib/noise";
import { askKeys, streamAsk, type Answer, type AnswerClaim, type AskRequest, type Pack, type StreamEvent } from "./api";

export type Phase = "searching" | "writing" | "verifying" | "done";

/** 지금 답을 만드는 질문 하나 — 이벤트 순서대로 채워진다(근거 묶음 → 검증된 주장 → 최종 답). */
export interface LiveTurn {
  question: string;
  prediction?: string;
  phase: Phase;
  threadId?: string;
  turnId?: string;
  pack?: Pack;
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
      return { ...turn, pack: d.pack as Pack, threadId: d.threadId as string, turnId: d.turnId as string };
    case "delta":
      return { ...turn, claims: [...turn.claims, d.claim as AnswerClaim] };
    case "verified":
      return { ...turn, answer: d.answer as Answer };
    case "error":
      return { ...turn, error: String(d.message ?? t("ask.error")) };
    case "done":
      return { ...turn, phase: "done", threadId: (d.threadId as string) || turn.threadId };
    default:
      return turn;
  }
}

/** 질문 하나를 흘려 받는다. 끝나면 onDone(threadId) — 대화·목록을 다시 읽게 한다. */
export function useAskStream(ws: string, onDone: (threadId: string) => void) {
  const client = useQueryClient();
  const noise = useIncludeNoise();
  const [live, setLive] = useState<LiveTurn | null>(null);
  const abort = useRef<AbortController | null>(null);
  const last = useRef<AskRequest | null>(null);
  const done = useRef(onDone);
  done.current = onDone;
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
