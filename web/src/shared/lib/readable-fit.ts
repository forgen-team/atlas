// @xyflow 캔버스의 "읽히는 맞춤": 전체를 맞추되 글자가 읽히는 배율 밑으로는 줄이지 않는다.
// 넘치면 왼쪽 위부터 보이고 끌어서(또는 휠로) 옮겨 본다. 그래프 캔버스(lazy chunk)에서만 쓴다.
import { useEffect } from "react";
import { getNodesBounds, useReactFlow, useStore, type Rect } from "@xyflow/react";

/** 최소 배율 — 노드 제목 14px·보조 13px 이 화면에서 12px·11px 이상으로 보이는 값. */
export const READABLE_ZOOM = 0.86;

export interface ReadableFitOptions {
  /** 가장자리 여백(px) */
  padding: number;
  maxZoom: number;
  minZoom: number;
  /** 세로가 남을 때 가운데 둘지, 위에 붙일지 */
  align: "top" | "center";
  /** 오른쪽에 비워 둘 폭(px) — 오른쪽 위 확대 컨트롤 자리. 다 들어갈 때 내용이 그 밑에 깔리지 않는다. */
  reserveRight?: number;
}

export const READABLE_FIT: ReadableFitOptions = { padding: 16, maxZoom: 1.1, minZoom: READABLE_ZOOM, align: "center" };

/** 내용 범위·캔버스 크기 → 보기(x·y·배율). 다 들어가면 가운데(세로는 align), 넘치면 왼쪽 위부터. */
export function readableViewport(bounds: Rect, size: { width: number; height: number }, o: ReadableFitOptions) {
  const w = Math.max(1, size.width - 2 * o.padding - (o.reserveRight ?? 0));
  const h = Math.max(1, size.height - 2 * o.padding);
  const fit = Math.min(w / Math.max(1, bounds.width), h / Math.max(1, bounds.height));
  const zoom = Math.max(o.minZoom, Math.min(o.maxZoom, fit));
  const cw = bounds.width * zoom;
  const ch = bounds.height * zoom;
  const x = (cw <= w ? o.padding + (w - cw) / 2 : o.padding) - bounds.x * zoom;
  const y = (o.align === "center" && ch <= h ? o.padding + (h - ch) / 2 : o.padding) - bounds.y * zoom;
  return { x, y, zoom };
}

/**
 * <ReactFlow> 안에 둔다. 처음, 배치가 바뀔 때(fitKey), 캔버스 크기가 바뀔 때(옆 패널이 열림·창 폭) 다시 맞춘다.
 * ReactFlow 의 fitView 는 배율 하한이 없어 큰 그래프를 점 크기로 줄이므로 쓰지 않는다.
 */
export function ReadableFit({ fitKey, options = READABLE_FIT }: { fitKey: unknown; options?: ReadableFitOptions }) {
  const width = useStore((s) => s.width);
  const height = useStore((s) => s.height);
  const { getNodes, setViewport } = useReactFlow();
  useEffect(() => {
    if (!width || !height) { return; }
    const nodes = getNodes();
    if (nodes.length === 0) { return; }
    void setViewport(readableViewport(getNodesBounds(nodes), { width, height }, options));
  }, [width, height, fitKey, options, getNodes, setViewport]);
  return null;
}
