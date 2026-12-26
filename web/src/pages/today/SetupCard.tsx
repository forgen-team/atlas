import { useState } from "react";
import { Button, Section, useConfirm } from "@forgen-team/ui";
import { useCollectNowAction } from "@/src/app/chrome";
import { useCollection } from "@/src/pages/settings/collect/collect-plan-api";
import { CollectNowW } from "@/src/pages/settings/collect/CollectNowW";
import { CollectorProgress } from "./CollectProgress";
import { useCollectorToken, useCreateCollectorToken } from "@/src/pages/settings/maclink-api";
import { describeError } from "@/src/shared/api/client";
import { isCollecting, useCollectNowRun, useJobs } from "@/src/shared/api/atlas";
import { AppLink } from "@/src/shared/lib/AppLink";
import { cn } from "@/src/shared/lib/cn";
import { useT, type MessageKey } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { useAppMode } from "@/src/shared/api/app-mode";
import { appPath, type TodayCard } from "./api";
import { NewWorkspaceSheet, TokenSheet } from "./SetupDialogs";

type Env = "W" | "S";

/** 재설계 §1-4 — 단계 이름·문장 키(서버가 stepTitle·stepText 를 주면 그것이 이긴다). */
const STEPS: Record<Env, Array<[MessageKey, MessageKey]>> = {
  W: [["today.setup.w1.name", "today.setup.w1.text"], ["today.setup.w2.name", "today.setup.w2.text"], ["today.setup.w3.name", "today.setup.w3.text"]],
  S: [["today.setup.s1.name", "today.setup.s1.text"], ["today.setup.s2.name", "today.setup.s2.text"], ["today.setup.s3.name", "today.setup.s3.text"]],
};

/** W ①: [맥 연결 토큰 만들기] → 토큰 대화상자. 만든 뒤에는 "맥의 응답을 기다리는 중" + [토큰 다시 보기]. */
function MacLinkStep() {
  const t = useT();
  const state = useCollectorToken();
  const create = useCreateCollectorToken();
  const confirm = useConfirm();
  const target = useAppMode().data?.publishTo ?? `${window.location.origin}/apps-api/atlas`;
  const [token, setToken] = useState<string | null>(null);
  const [open, setOpen] = useState(false);
  const make = () => create.mutate(undefined, {
    onSuccess: (r) => { setToken(r.token); setOpen(true); },
    onError: (err) => notify(t("today.setup.token_failed", { error: describeError(err) }), "error"),
  });
  // 토큰은 만든 응답에서 한 번만 온다 — 이 화면이 들고 있지 않으면 새로 만들어야 하고, 그러면 이전 토큰은 폐기된다.
  const reopen = async () => {
    if (token) { setOpen(true); return; }
    const ok = await confirm({ title: t("today.setup.renew.title"), description: t("today.setup.renew.description"), confirmLabel: t("today.setup.renew.confirm"), tone: "neutral" });
    if (ok) { make(); }
  };
  const waiting = Boolean(token ?? state.data);
  return (
    <>
      {waiting ? (
        <div className="flex flex-wrap items-center gap-3">
          <span role="status" className="text-sm text-fg-secondary">{t("today.setup.waiting")}</span>
          <Button disabled={create.isPending} onClick={() => void reopen()}>{t("today.setup.show_token")}</Button>
        </div>
      ) : (
        <Button variant="primary" disabled={create.isPending || state.isLoading} onClick={make}>{t("today.setup.make_token")}</Button>
      )}
      {token ? <TokenSheet open={open} onOpenChange={setOpen} token={token} target={target} /> : null}
    </>
  );
}

/** W ③: [지금 모으기] → 맥이 알리는 `받음 → 수집 → 분석 → 올림`(설정 › 수집과 같은 부품). */
function MacCollectStep() {
  const state = useCollection().data;
  return <CollectNowW workspaces={state?.workspaces ?? []} check={state?.requestCheck} />;
}

const S_STAGES: MessageKey[] = ["today.stage.parse", "today.stage.graph", "today.stage.history", "today.stage.policy", "today.stage.narrate"];
const STAGE_OF_JOB: Record<string, number> = { snapshot: 0, graph: 1, history: 2, policy: 3, extract: 3, narrate: 4 };

/** S ③: [지금 모으기] → 도는 동안 진행 단계 `파싱 → 그래프 → 이력 → 정책 후보 → 서술`(맥 연결이면 `→ 올림`). */
function CollectStep({ ws }: { ws: string | null }) {
  const t = useT();
  const collectNow = useCollectNowAction();
  const jobs = useJobs(ws).data ?? [];
  const run = useCollectNowRun(ws).data;
  const active = jobs.filter((j) => j.state === "queued" || j.state === "running");
  const stages = (run?.upload ? [...S_STAGES, "today.stage.upload" as const] : S_STAGES).map((k) => t(k));
  if (run?.state === "upload") { return <CollectorProgress stages={stages} current={stages.length - 1} />; }
  if (active.length > 0) {
    return <CollectorProgress stages={stages} current={Math.min(...active.map((j) => STAGE_OF_JOB[j.kind] ?? 0))} />;
  }
  if (isCollecting(run)) { return <CollectorProgress stages={stages} current={run?.state === "analyze" ? S_STAGES.length - 1 : 0} />; }
  return <Button variant="primary" disabled={!collectNow} onClick={() => collectNow?.()}>{t("today.setup.collect_now")}</Button>;
}

function NewWorkspaceStep() {
  const t = useT();
  const [open, setOpen] = useState(false);
  return (
    <>
      <Button variant="primary" onClick={() => setOpen(true)}>{t("today.workspace.create")}</Button>
      <NewWorkspaceSheet open={open} onOpenChange={setOpen} />
    </>
  );
}

function LinkStep({ to, label }: { to: string; label: string }) {
  return <Button asChild variant="primary"><AppLink to={to}>{label}</AppLink></Button>;
}

/** 지금 단계의 주 버튼 1개(정책 23 §5). */
function StepAction({ env, step, card, ws }: { env: Env; step: number; card: TodayCard; ws: string | null }) {
  const t = useT();
  const href = card.onboarding?.stepHref ? appPath(card.onboarding.stepHref) : null;
  if (__WITEMS__ && env === "W") {
    if (step === 1) { return <MacLinkStep />; }
    if (step === 2) { return <LinkStep to="/settings/collect?new=1" label={t("today.setup.w2.name")} />; }
    return <MacCollectStep />;
  }
  if (step === 1) { return <NewWorkspaceStep />; }
  if (step === 2) { return <LinkStep to={href ?? (ws ? `/settings/collect/${encodeURIComponent(ws)}` : "/settings/collect")} label={t("today.setup.add_folder")} />; }
  return <CollectStep ws={ws} />;
}

/** 3단계 목록 — 끝남 · 지금 · 다음. */
function StepList({ names, step }: { names: string[]; step: number }) {
  const t = useT();
  return (
    <ol aria-label={t("today.setup.steps")} className="mt-4 flex flex-col gap-2">
      {names.map((name, i) => {
        const n = i + 1;
        const state = t(n < step ? "today.setup.state.done" : n === step ? "today.setup.state.now" : "today.setup.state.next");
        return (
          <li key={name} aria-current={n === step ? "step" : undefined} className="flex items-center gap-2 text-sm">
            <span aria-hidden="true" className={cn("block size-2 rounded-full", n < step ? "bg-success" : n === step ? "bg-accent" : "bg-line")} />
            <span className={n === step ? "font-medium text-fg" : "text-fg-secondary"}>{name}</span>
            <span className="text-xs text-fg-muted">{state}</span>
          </li>
        );
      })}
    </ol>
  );
}

/** 첫 사용 카드(재설계 §1-4, 시안 setupCard): `n/3 · 단계 이름` / 큰 글씨 단계 문장 / 주 버튼 / 3단계 목록. */
export function SetupCard({ card, readOnly, ws }: { card: TodayCard; readOnly: boolean; ws: string | null }) {
  const t = useT();
  const env: Env = __WITEMS__ && readOnly ? "W" : "S";
  const ob = card.onboarding;
  const step = Math.min(3, Math.max(1, ob?.step ?? 1));
  const names = STEPS[env].map(([name], i) => (i + 1 === step && ob?.stepTitle ? ob.stepTitle : t(name)));
  const text = ob?.stepText || t(STEPS[env][step - 1]![1]);
  return (
    <Section variant="card" aria-label={t("today.setup.label")}>
      <p className="text-sm font-medium text-fg-secondary">{step}/3 · {names[step - 1]}</p>
      <p className="mb-3 mt-1 text-xl font-semibold text-fg">{text}</p>
      <StepAction env={env} step={step} card={card} ws={ws} />
      <StepList names={names} step={step} />
    </Section>
  );
}
