import { Fragment, useState } from "react";
import { useT } from "@/src/shared/i18n";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn } from "@/src/shared/lib/cn";
import { useFeatureLinks } from "@/src/pages/features/links";
import { Button } from "@forgen-team/ui";
import type { Certainty, ImpactNode } from "./api";
import { CERTAINTY, edgeKindText } from "./labels";

/** 확실성 배지: 기호 + 이름(정적 확정 / 문자열 대조 / 이름만 일치 / 이력 추정). */
export function CertaintyBadge({ certainty }: { certainty: Certainty | "history" }) {
  const c = CERTAINTY[certainty] ?? CERTAINTY.name_only;
  const t = useT();
  return (
    <span className={cn("inline-flex shrink-0 items-center gap-1 text-xs", c.tone)} title={t("code.cert.title", { label: t(c.label) })}>
      <span aria-hidden="true">{c.mark}</span>{t(c.label)}
    </span>
  );
}

/** 경로를 `/` 뒤에서만 끊기게(점검 A4 "routes/in / dex.ts"): 조각 사이에 <wbr>. 한 조각이 줄보다 길 때만 body 의 overflow-wrap 이 끊는다. */
export function BreakablePath({ path }: { path: string }) {
  const parts = path.split("/");
  return <>{parts.map((part, i) => <Fragment key={i}>{part}{i < parts.length - 1 ? <>/<wbr /></> : null}</Fragment>)}</>;
}

/** 노드 이름: 저장소 · 경로(#심볼) — 긴 경로는 `/` 뒤에서 줄을 바꿔 폰 폭에서도 가로로 넘치지 않는다. */
export function NodeName({ node }: { node: ImpactNode }) {
  const name = node.symbol ? node.symbol.slice(node.symbol.indexOf("#") + 1) : null;
  const t = useT();
  const href = useFeatureLinks().file(`${node.source}:${node.path}`);
  const label = name ?? node.path.split("/").pop();
  return (
    <span className="flex min-w-0 flex-col">
      <span className="text-sm text-fg">
        {/* 이름을 누르면 그 파일이 든 기능 페이지의 코드 위치로(QA-10) — 든 기능이 없으면 글 */}
        {href ? <AppLink to={href} className="font-medium underline-offset-2 hover:underline">{label}</AppLink> : <span className="font-medium">{label}</span>}
        {node.test ? <span className="ml-1.5 rounded bg-canvas-subtle px-1.5 py-0.5 text-xs text-fg-secondary">{t("code.impact.test_badge")}</span> : null}
      </span>
      <span className="text-xs text-fg-secondary">
        {node.source} · <BreakablePath path={node.path} />{node.line ? `:${node.line}` : ""}{node.component ? ` · ${node.component}` : ""}
      </span>
    </span>
  );
}

function NodeRow({ node, label }: { node: ImpactNode; label?: string }) {
  const v = node.via;
  const t = useT();
  return (
    <li className="flex flex-col gap-1 px-3 py-2 fold:flex-row fold:items-start fold:justify-between fold:gap-3">
      <NodeName node={node} />
      {v ? (
        <span className="flex shrink-0 flex-wrap items-center gap-x-2 gap-y-1 fold:max-w-[45%] fold:justify-end">
          <span className="text-xs text-fg-secondary">{label ?? edgeKindText(v.kind)}{v.cross ? t("code.impact.cross") : ""}</span>
          <CertaintyBadge certainty={v.certainty} />
          {v.detail ? <span className="w-full break-all text-xs text-fg-muted fold:text-right">{v.detail}</span> : null}
        </span>
      ) : null}
    </li>
  );
}

const PAGE = 30;

/** 노드 목록 — 길면 30개씩 더 보기. */
export function NodeList({ nodes, label, edgeLabel }: { nodes: ImpactNode[]; label: string; edgeLabel?: string }) {
  const [shown, setShown] = useState(PAGE);
  const t = useT();
  return (
    <div className="flex flex-col gap-2">
      <ul aria-label={label} className="flex flex-col divide-y divide-line-subtle rounded-xl border border-line">
        {nodes.slice(0, shown).map((n) => <NodeRow key={n.id} node={n} label={edgeLabel} />)}
      </ul>
      {nodes.length > shown ? <div><Button onClick={() => setShown(shown + PAGE)}>{t("code.more_n", { count: nodes.length - shown })}</Button></div> : null}
    </div>
  );
}

/** 깊이별 묶음: 깊이 1(직접 의존) → 2 → 3. */
export function DepthGroups({ nodes }: { nodes: ImpactNode[] }) {
  const depths = [...new Set(nodes.map((n) => n.depth))].sort((a, b) => a - b);
  const t = useT();
  return (
    <div className="flex flex-col gap-4">
      {depths.map((d) => {
        const group = nodes.filter((n) => n.depth === d);
        return (
          <section key={d} aria-labelledby={`depth-${d}`} className="flex flex-col gap-2">
            <h3 id={`depth-${d}`} className="text-sm font-medium text-fg">
              {t("code.depth_n", { depth: d })}{d === 1 ? t("code.impact.depth_direct") : ""} <span className="font-normal text-fg-muted tabular-nums">{group.length}</span>
            </h3>
            <NodeList nodes={group} label={t("code.impact.depth_list", { depth: d })} />
          </section>
        );
      })}
    </div>
  );
}
