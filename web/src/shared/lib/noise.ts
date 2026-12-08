import { useSyncExternalStore } from "react";
import { labelsOf } from "./labels-of";

/**
 * "테스트·생성 파일 포함"(설계 §12.1 노이즈 빼기) — 지도·흐름·영향·질문이 함께 쓰는 한 스위치. 기본은 끔.
 * 끄면 서버가 테스트·목·픽스처·스토리북·생성 파일·문서 저장소를 빼고 보낸다(지우지는 않는다). 켜면 요청에 `noise=1` 을 붙인다.
 */
const KEY = "atlas.includeNoise";
const listeners = new Set<() => void>();

function read(): boolean {
  try {
    return window.localStorage.getItem(KEY) === "1";
  } catch {
    return false; // 저장소를 못 쓰면(사생활 모드 등) 기본값
  }
}

export function setIncludeNoise(on: boolean): void {
  try {
    if (on) { window.localStorage.setItem(KEY, "1"); } else { window.localStorage.removeItem(KEY); }
  } catch (err) {
    console.warn("atlas: could not store the noise switch", err);
  }
  listeners.forEach((l) => l());
}

function subscribe(l: () => void): () => void {
  listeners.add(l);
  return () => listeners.delete(l);
}

export function useIncludeNoise(): boolean {
  return useSyncExternalStore(subscribe, read, () => false);
}

/** path 에 noise=1 을 붙인다(켰을 때만). */
export function withNoise(path: string, on: boolean): string {
  if (!on) { return path; }
  return `${path}${path.includes("?") ? "&" : "?"}noise=1`;
}

/** 숨긴 이유(internal/filerole 의 reason) → 사람 말 */
const REASONS: Record<string, string> = labelsOf({
  test: "common.noise.test",
  generated: "common.noise.generated",
  excluded: "common.noise.excluded",
  doc_repo: "common.noise.doc_repo",
  config_repo: "common.noise.config_repo",
});

export function noiseReasonLabel(reason: string): string {
  return REASONS[reason] ?? reason;
}
