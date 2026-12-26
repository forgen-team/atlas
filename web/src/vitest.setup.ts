// witems apps/web/src/vitest.setup.ts 와 같은 설정: jest-dom 매처, 테스트마다 렌더 정리.
import "@testing-library/jest-dom/vitest";
import { afterEach, beforeEach, vi } from "vitest";
import { cleanup } from "@testing-library/react";
import { setLang } from "@/src/shared/i18n";

// Screens are tested in Korean unless a test switches (setLang("en")) — most assertions read the Korean texts.
beforeEach(() => { setLang("ko"); });

afterEach(() => {
  cleanup();
  vi.clearAllMocks();
  vi.unstubAllGlobals();
  localStorage.clear();
});

// @forgen-team/ui(SEED) 가 쓰는데 jsdom 에 없는 것들 — 디자인 패키지 test/setup.ts 와 같다
class ResizeObserverStub { observe() {} unobserve() {} disconnect() {} }
(globalThis as unknown as { ResizeObserver: typeof ResizeObserverStub }).ResizeObserver ??= ResizeObserverStub;
(Element.prototype as unknown as { scrollIntoView: () => void }).scrollIntoView ??= () => {};
(HTMLElement.prototype as unknown as { hasPointerCapture: () => boolean }).hasPointerCapture ??= () => false;
const cssGlobal = globalThis as unknown as { CSS?: { supports?: (...a: string[]) => boolean } };
cssGlobal.CSS ??= {};
cssGlobal.CSS.supports ??= () => false;
