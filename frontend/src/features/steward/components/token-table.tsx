import { formatDate, formatDateTime } from "../../../shared/lib/time";
import { Button, type Column, DataTable, StatusTag, VisuallyHidden } from "../../../shared/ui";
import type { TokenDTO } from "../api/decoders";
import { scopeLabels } from "./token-messages";
import { ScopeIcon } from "./token-scope";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

type TokenTableProps = {
  tokens: readonly TokenDTO[];
  /** 当前时间（毫秒），用来判断是否已过期。 */
  now: number;
  /** 有吊销在进行中：各行的“吊销”暂时停用。 */
  busy: boolean;
  onRevoke: (token: TokenDTO) => void;
};

/** 令牌列表：名称、权限、末四位、创建与过期时间、上次使用时间，行尾是“吊销”。已过期的令牌仍列出，方便清理。 */
export function TokenTable({ tokens, now, busy, onRevoke }: TokenTableProps) {
  const m = useMessages(stewardMessages);
  const columns: Column<TokenDTO>[] = [
    { id: "name", header: m.tokenName, rowHeader: true, cell: (token) => token.name },
    { id: "scope", header: m.scope, nowrap: true, cell: (token) => <StatusTag icon={<ScopeIcon scope={token.scope} size={14} />}>{scopeLabels[token.scope]}</StatusTag> },
    { id: "tail", header: m.lastFour, nowrap: true, cell: (token) => <code>{token.tail}</code> },
    { id: "created", header: m.createdAt, nowrap: true, cell: (token) => formatDate(token.created_at) },
    {
      id: "expires",
      header: m.expiresAt,
      nowrap: true,
      cell: (token) => {
        if (token.expires_at === null) return m.noExpiry;
        return Date.parse(token.expires_at) <= now ? <StatusTag tone="outline">{m.expired}</StatusTag> : formatDate(token.expires_at);
      },
    },
    { id: "used", header: m.lastUsed, nowrap: true, cell: (token) => (token.last_used_at === null ? m.neverUsed : formatDateTime(token.last_used_at)) },
    {
      id: "actions",
      header: m.actions,
      headerContent: <VisuallyHidden>{m.actions}</VisuallyHidden>,
      hideLabelWhenStacked: true,
      nowrap: true,
      cell: (token) => (
        <Button disabled={busy} aria-label={m.revokeTokenLabel(token.name)} onClick={() => onRevoke(token)}>
          {m.revokeEllipsis}
        </Button>
      ),
    },
  ];
  return <DataTable caption={m.accessTokens} columns={columns} rows={tokens} rowKey={(token) => token.id} />;
}
