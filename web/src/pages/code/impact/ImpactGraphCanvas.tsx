// Lazy chunk: @xyflow/react 는 그래프 보기를 켤 때만 읽는다(지도 이웃 그래프와 같은 방식).
import { memo, useMemo } from "react";
import { Background, Controls, Handle, MarkerType, Position, ReactFlow, type Edge, type Node, type NodeHandle, type NodeProps } from "@xyflow/react";
import { READABLE_FIT, ReadableFit, type ReadableFitOptions } from "@/src/shared/lib/readable-fit";
import { useFlowColorMode } from "@/src/shared/lib/use-flow-color-mode";
import { useT } from "@/src/shared/i18n/react";
import { cn } from "@/src/shared/lib/cn";
import { CERTAINTY } from "./labels";
import { NODE_W, REASONS, hoverPath, layoutImpactGraph, type GraphModel, type LayoutItem } from "./impactGraphModel";

interface ItemData extends Record<string, unknown> {
  item: LayoutItem;
  selected: boolean;
  title: string;
  onSelect: (key: string) => void;
  onToggle: (column: string, open: boolean) => void;
}

type ItemNode = Node<ItemData, "item">;

/** 열이 많아 넘치면 왼쪽 위(바꾼 파일)부터 — 글자가 읽히는 배율은 지킨다. 오른쪽 위 확대 컨트롤 자리는 비운다(QA-30). */
const FIT: ReadableFitOptions = { ...READABLE_FIT, align: "top", reserveRight: 44 };

/** 손잡이 자리를 미리 알려 준다 — 측정 전(첫 그림·테스트)에도 선이 그려진다. */
const fileHandles = (h: number): NodeHandle[] => [
  { type: "target", position: Position.Left, x: 0, y: h / 2 },
  { type: "source", position: Position.Right, x: NODE_W, y: h / 2 },
];

const handle = "!h-1.5 !w-1.5 !border-0 !bg-line-strong";

function FileBox({ item, selected, title, onSelect }: ItemData) {
  const f = item.file;
  const t = useT();
  if (!f) { return null; }
  const color = REASONS[f.reason].color;
  const tint = Math.round(6 + 26 * f.weight);
  const symbols = f.symbols.length > 0 ? t("code.igraph.symbols", { count: f.symbols.length }) : "";
  return (
    <>
      <Handle type="target" position={Position.Left} className={handle} />
      <button
        type="button"
        onClick={() => onSelect(f.key)}
        title={title}
        aria-label={`${f.source} · ${f.path}, ${f.seed ? t("code.igraph.seed") : t(REASONS[f.reason].label)}${symbols}${f.folded ? t("code.igraph.folded_aria") : ""}`}
        aria-pressed={selected}
        style={{
          width: NODE_W,
          height: item.h,
          borderLeftColor: color,
          background: `color-mix(in srgb, ${color} ${tint}%, var(--color-bg-elevated))`,
          opacity: f.folded ? 0.45 : 1,
        }}
        className={cn(
          "flex flex-col items-start justify-center gap-1 rounded-md border border-l-4 px-3 text-left text-sm leading-tight text-fg",
          "focus-visible:outline focus-visible:outline-2 focus-visible:outline-offset-2 focus-visible:outline-focus",
          selected ? "border-fg ring-2 ring-fg" : f.seed ? "border-fg" : "border-line-strong",
          f.weight >= 0.6 || f.seed ? "font-semibold" : "font-normal",
        )}
      >
        <span className="w-full truncate">{f.name}</span>
        <span className="w-full truncate text-[13px] font-normal text-fg-secondary">{f.path.split("/").slice(-3, -1).join("/") || "/"}{symbols}</span>
      </button>
      <Handle type="source" position={Position.Right} className={handle} />
    </>
  );
}

function ItemImpl({ data }: NodeProps<ItemNode>) {
  const { item } = data;
  if (item.kind === "file") { return <FileBox {...data} />; }
  if (item.kind === "more") {
    const open = item.open === true;
    return (
      <button
        type="button"
        onClick={() => data.onToggle(item.column, !open)}
        style={{ width: NODE_W, height: item.h }}
        className="rounded-md border border-dashed border-line-strong bg-canvas text-[13px] text-fg-secondary hover:bg-canvas-hover focus-visible:outline focus-visible:outline-2 focus-visible:outline-focus"
      >
        {item.label}
      </button>
    );
  }
  return (
    <div style={{ width: NODE_W, height: item.h }} className={cn("flex items-end truncate", item.kind === "header" ? "text-[15px] font-medium text-fg" : "text-[13px] text-fg-muted")}>
      {item.label}
    </div>
  );
}

const Item = memo(ItemImpl);
const nodeTypes = { item: Item };

export interface ImpactGraphCanvasProps {
  model: GraphModel;
  selected: string | null;
  onSelect: (key: string) => void;
  onToggle: (column: string, open: boolean) => void;
}

function toEdge(e: GraphModel["edges"][number]): Edge {
  const color = REASONS[e.reason].color;
  return {
    id: e.id,
    source: e.from,
    target: e.to,
    type: "smoothstep",
    ariaLabel: `${REASONS[e.reason].label} (${CERTAINTY[e.certainty]?.label ?? e.certainty})`,
    markerEnd: { type: MarkerType.ArrowClosed, color, width: 12, height: 12 },
    style: { stroke: color, strokeWidth: 1.5, strokeDasharray: e.dashed ? "5 4" : undefined, opacity: 0.8 },
  };
}

export default function ImpactGraphCanvas({ model, selected, onSelect, onToggle }: ImpactGraphCanvasProps) {
  const t = useT();
  const items = useMemo(() => layoutImpactGraph(model, t), [model, t]);
  const [themeRef, colorMode] = useFlowColorMode();
  const nodes = useMemo<ItemNode[]>(() => items.map((item) => ({
    id: item.id,
    type: "item",
    position: { x: item.x, y: item.y },
    initialWidth: NODE_W,
    initialHeight: item.h,
    selectable: false,
    handles: item.kind === "file" ? fileHandles(item.h) : undefined,
    data: { item, selected: item.id === selected, title: item.file ? hoverPath(item.file, model.byId) : "", onSelect, onToggle },
  })), [items, model, selected, onSelect, onToggle]);
  const edges = useMemo(() => model.edges.map((e) => toEdge(e)), [model]);
  return (
    <div ref={themeRef} className="h-full w-full">
      <ReactFlow
        nodes={nodes}
        edges={edges}
        nodeTypes={nodeTypes}
        colorMode={colorMode}
        minZoom={0.1}
        nodesDraggable={false}
        nodesConnectable={false}
        elementsSelectable={false}
        // 노드 안 버튼의 마우스 클릭은 React Flow 가 끌기로 가져가므로 여기서도 받는다(키보드는 버튼). 두 번 불려도 결과가 같게.
        onNodeClick={(_, node) => {
          const item = (node.data as ItemData).item;
          if (item.kind === "file") { onSelect(item.id); }
          if (item.kind === "more") { onToggle(item.column, item.open !== true); }
        }}
        aria-label={t("code.igraph.label")}
      >
        <Background />
        <Controls showInteractive={false} position="top-right" />
        <ReadableFit fitKey={items} options={FIT} />
      </ReactFlow>
    </div>
  );
}
