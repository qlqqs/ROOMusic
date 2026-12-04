import { useEffect, useId, useRef, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, Notice } from "../../../shared/ui";
import type { CreatedTokenDTO } from "../api/decoders";
import styles from "./token-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type CreatedTokenProps = {
  titleId: string;
  token: CreatedTokenDTO;
  onDone: () => void;
};

/** Claude Code 添加这个 MCP 服务的命令；地址取当前页面的来源。 */
export function connectCommand(origin: string, token: string): string {
  return `claude mcp add --transport http roomusic ${origin}/api/v1/mcp --header "Authorization: Bearer ${token}"`;
}

/**
 * 签发成功后显示一次明文与接入命令。两段文字都放在只读文本框里，点进去就全选，方便在不能用剪贴板接口的环境
 * （经 http 访问局域网里的实例时浏览器不提供）手动复制；能用时另有“复制”按钮。
 */
export function CreatedToken({ titleId, token, onDone }: CreatedTokenProps) {
  const m = useMessages(stewardMessages);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => headingRef.current?.focus(), []);
  return (
    <>
      <DialogHeader titleId={titleId} title={m.tokenCreated(token.name)} headingRef={headingRef} />
      <DialogBody>
        <Notice tone="warning">{m.tokenOnce}</Notice>
        <CopyField kind="token" label={m.token} value={token.token} rows={2} />
        <CopyField kind="command" label={m.connectClaude} value={connectCommand(window.location.origin, token.token)} rows={4} />
      </DialogBody>
      <DialogFooter>
        <Button variant="primary" onClick={onDone}>
          {m.done}
        </Button>
      </DialogFooter>
    </>
  );
}

function CopyField({ kind, label, value, rows }: { kind: "token" | "command"; label: string; value: string; rows: number }) {
  const m = useMessages(stewardMessages);
  const id = useId();
  const [copied, setCopied] = useState(false);
  const canCopy = typeof navigator !== "undefined" && navigator.clipboard !== undefined;
  return (
    <div className={styles.secretRow}>
      <label htmlFor={id} className={styles.secretLabel}>
        {label}
      </label>
      <textarea id={id} className={styles.secret} readOnly rows={rows} value={value} spellCheck={false} onFocus={(event) => event.target.select()} />
      {canCopy ? (
        <Button
          onClick={() => {
            void navigator.clipboard.writeText(value).then(() => setCopied(true));
          }}
        >
          {copied ? m.copied : kind === "token" ? m.copyToken : m.copyCommand}
        </Button>
      ) : null}
    </div>
  );
}
