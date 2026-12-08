import { Check, Copy, ExternalLink } from "lucide-react";
import { type ReactNode, useEffect, useId, useRef, useState } from "react";
import { Button, DialogBody, DialogFooter, DialogHeader, Notice } from "../../../shared/ui";
import type { CreatedTokenDTO } from "../api/decoders";
import styles from "./token-dialog.module.css";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";
import { PROJECT_REPOSITORY } from "../report/issue-link";

type CreatedTokenProps = {
  titleId: string;
  token: CreatedTokenDTO;
  onDone: () => void;
};

/** Claude Code 添加这个 MCP 服务的命令；地址取当前页面的来源。 */
export function connectCommand(origin: string, token: string): string {
  return `claude mcp add --transport http roomusic ${origin}/api/v1/mcp --header "Authorization: Bearer ${token}"`;
}

/** 上传脚本读取的配置文件内容（docs/upload/roomusic-upload.sh）。 */
export function uploadConfig(origin: string, token: string): string {
  return `ROOMUSIC_URL=${origin}\nROOMUSIC_TOKEN=${token}`;
}

export const UPLOAD_API_DOCS = `${PROJECT_REPOSITORY}/blob/main/docs/upload-api.md`;

/**
 * 签发成功后显示一次明文，以及接下来怎么用：读和读写令牌给 Claude Code 的接入命令；
 * “仅上传”令牌连不上管家，给上传脚本的配置和使用说明的链接。
 * 文字放在只读文本框里，点进去就全选，方便在不能用剪贴板接口的环境（经 http 访问局域网里的实例时浏览器不提供）手动复制；
 * 能用时框的右上角有复制图标。
 */
export function CreatedToken({ titleId, token, onDone }: CreatedTokenProps) {
  const m = useMessages(stewardMessages);
  const headingRef = useRef<HTMLHeadingElement>(null);
  useEffect(() => headingRef.current?.focus(), []);
  const origin = window.location.origin;
  return (
    <>
      <DialogHeader titleId={titleId} title={m.tokenCreated(token.name)} headingRef={headingRef} />
      <DialogBody>
        <Notice tone="warning">{m.tokenOnce}</Notice>
        <CopyField label={m.token} copyLabel={m.copyToken} value={token.token} rows={2} />
        {token.scope === "upload" ? (
          <CopyField
            label={m.uploadConfig}
            copyLabel={m.copyConfig}
            value={uploadConfig(origin, token.token)}
            rows={2}
            lines
            hint={m.uploadConfigHint}
            action={
              <a className={styles.docLink} href={UPLOAD_API_DOCS} target="_blank" rel="noreferrer">
                {m.uploadApiDocs}
                <ExternalLink size={14} aria-hidden="true" />
              </a>
            }
          />
        ) : (
          <CopyField label={m.connectClaude} copyLabel={m.copyCommand} value={connectCommand(origin, token.token)} rows={3} />
        )}
      </DialogBody>
      <DialogFooter>
        <Button variant="primary" onClick={onDone}>
          {m.done}
        </Button>
      </DialogFooter>
    </>
  );
}

type CopyFieldProps = {
  label: string;
  copyLabel: string;
  value: string;
  rows: number;
  /** 标签行右侧的链接。 */
  action?: ReactNode;
  /** 框下方的一行说明。 */
  hint?: string;
  /** 按行显示、不自动换行（配置文件），过长时横向滚动。 */
  lines?: boolean;
};

/** 复制后图标换成对勾、读屏名换成“已复制”，两秒后复原。 */
function CopyField({ label, copyLabel, value, rows, action, hint, lines = false }: CopyFieldProps) {
  const m = useMessages(stewardMessages);
  const id = useId();
  const hintId = useId();
  const [copied, setCopied] = useState(false);
  const canCopy = typeof navigator !== "undefined" && navigator.clipboard !== undefined;
  useEffect(() => {
    if (!copied) return;
    const timer = window.setTimeout(() => setCopied(false), 2000);
    return () => window.clearTimeout(timer);
  }, [copied]);
  return (
    <div className={styles.secretRow}>
      <div className={styles.secretHead}>
        <label htmlFor={id} className={styles.secretLabel}>
          {label}
        </label>
        {action}
      </div>
      <div className={styles.secretBox}>
        <textarea
          id={id}
          className={styles.secret}
          data-copyable={canCopy ? "" : undefined}
          data-lines={lines ? "" : undefined}
          wrap={lines ? "off" : undefined}
          readOnly
          rows={rows}
          value={value}
          spellCheck={false}
          aria-describedby={hint === undefined ? undefined : hintId}
          onFocus={(event) => event.target.select()}
        />
        {canCopy ? (
          <span className={styles.copy}>
            <Button
              variant="icon"
              icon={copied ? <Check size={16} /> : <Copy size={16} />}
              label={copied ? m.copied : copyLabel}
              onClick={() => {
                void navigator.clipboard.writeText(value).then(() => setCopied(true));
              }}
            />
          </span>
        ) : null}
      </div>
      {hint === undefined ? null : (
        <p id={hintId} className={styles.hint}>
          {hint}
        </p>
      )}
    </div>
  );
}
