import { useState, type ReactNode } from "react";
import { Button, Sheet, TextField } from "@forgen-team/ui";
import { describeError } from "@/src/shared/api/client";
import { useCreateWorkspace } from "@/src/shared/api/atlas";
import { t, useT } from "@/src/shared/i18n";
import { notify } from "@/src/shared/lib/notice";
import { chooseWorkspace } from "@/src/shared/lib/workspace";

/** 대화창 본문: 키트 Sheet 본문은 아래 여백이 0 이라 마지막 줄(입력칸 힌트)이 푸터 선에 붙는다 — 본문 쪽에서 띄운다(oss-r6 S1). */
export const SHEET_BODY = "flex flex-col gap-3 pb-6";

/** 맥에 붙여 넣을 한 줄: 수집기 설정(주소·토큰, 루트는 기본) + 하루 한 번 깨우기 설치. */
export function setupCommand(target: string, token: string): string {
  return `printf '%s\\n%s\\n\\n' '${target}' '${token}' | atlas collector --setup && atlas collector --install-agent`;
}

async function copyText(text: string, done: string) {
  try {
    await navigator.clipboard.writeText(text);
    notify(done);
  } catch (err) {
    console.warn("atlas: copy failed", err);
    notify(t("today.copy_failed"), "error");
  }
}

function CommandLine({ label, command }: { label: string; command: string }) {
  return (
    <div className="flex flex-col gap-1">
      <span className="text-sm font-medium text-fg">{label}</span>
      <code className="block whitespace-pre-wrap break-all bg-canvas-subtle p-2 font-mono text-xs text-fg">{command}</code>
    </div>
  );
}

interface CommandSheetProps {
  open: boolean;
  onOpenChange: (open: boolean) => void;
  title: string;
  label: string;
  command: string;
  children?: ReactNode;
}

/** 명령 한 줄 + [명령 복사] 대화상자(시안 token·nowCmd). */
export function CommandSheet({ open, onOpenChange, title, label, command, children }: CommandSheetProps) {
  const t = useT();
  const footer = (
    <div className="flex justify-end">
      <Button variant="primary" onClick={() => void copyText(command, t("today.command.copied"))}>{t("today.command.copy")}</Button>
    </div>
  );
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title={title} desktop="dialog" footer={footer}>
      <div className={SHEET_BODY}>
        {children}
        <CommandLine label={label} command={command} />
      </div>
    </Sheet>
  );
}

/** 맥 연결 토큰(한 번만 보임) + 맥에서 붙여 넣을 명령 한 줄. */
export function TokenSheet({ open, onOpenChange, token, target }: { open: boolean; onOpenChange: (open: boolean) => void; token: string; target: string }) {
  const t = useT();
  return (
    <CommandSheet open={open} onOpenChange={onOpenChange} title={t("today.token.title")} label={t("today.token.command")} command={setupCommand(target, token)}>
      <TextField label={t("today.token.label")} readOnly value={token} description={t("today.token.once")}
        inputProps={{ onFocus: (e) => e.currentTarget.select() }} />
    </CommandSheet>
  );
}

/** 단독판 첫 사용 ①: 작업 공간 만들기(이름 하나). 만들면 그 작업 공간을 고른다. */
export function NewWorkspaceSheet({ open, onOpenChange }: { open: boolean; onOpenChange: (open: boolean) => void }) {
  const t = useT();
  const [name, setName] = useState("");
  const create = useCreateWorkspace();
  const ready = name.trim().length > 0 && !create.isPending;
  const submit = () => {
    if (!ready) { return; }
    create.mutate(name.trim(), {
      onSuccess: (ws) => { chooseWorkspace(ws.id); onOpenChange(false); setName(""); notify(t("today.workspace.created")); },
      onError: (err) => notify(t("today.workspace.failed", { error: describeError(err) }), "error"),
    });
  };
  const footer = <div className="flex justify-end"><Button variant="primary" disabled={!ready} onClick={submit}>{t("today.workspace.create")}</Button></div>;
  return (
    <Sheet open={open} onOpenChange={onOpenChange} title={t("today.workspace.create")} desktop="dialog" footer={footer}>
      <div className={SHEET_BODY}>
        <TextField label={t("today.workspace.name")} value={name} description={t("today.workspace.name_hint")} onValueChange={({ value }) => setName(value)}
          inputProps={{ onKeyDown: (e) => { if (e.key === "Enter") { submit(); } } }} />
      </div>
    </Sheet>
  );
}
