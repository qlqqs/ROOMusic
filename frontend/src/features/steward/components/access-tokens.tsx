import { KeyRound, Plus } from "lucide-react";
import { useState } from "react";
import { Button, ConfirmDialog, EmptyState, Notice, QueryContent, SettingsGroup, Skeleton, useMutationToast } from "../../../shared/ui";
import { MAX_TOKENS, type TokenDTO } from "../api/decoders";
import { useAccessTokens, useCreateToken, useRevokeToken } from "../hooks/use-access-tokens";
import { CreateTokenDialog } from "./create-token-dialog";
import { tokenFailureMessages } from "./token-messages";
import { TokenTable } from "./token-table";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 设置页 Agent 栏目里“访问令牌”一组的内容：自己的令牌列表、新建（对话框，成功后显示一次明文）与吊销（先确认）。
 * 明文只存在于签发请求的返回值里，关闭对话框时随请求状态一起丢弃。
 * 管理员另可签发只用于上传接口的“仅上传”令牌。
 * 管理员关闭成员使用管家时，成员仍能看到并吊销已有的令牌，但不能新建。
 */
export function AccessTokens({ admin }: { admin: boolean }) {
  const m = useMessages(stewardMessages);
  const tokens = useAccessTokens();
  const create = useCreateToken();
  const revoke = useRevokeToken();
  useMutationToast(revoke, {
    success: () => m.tokenRevoked(revoke.variables?.name ?? ""),
    failure: { title: m.revokeFailed, messages: tokenFailureMessages },
  });
  const [creating, setCreating] = useState(false);
  const [revoking, setRevoking] = useState<TokenDTO | null>(null);
  const available = tokens.data?.available ?? false;
  const full = (tokens.data?.tokens.length ?? 0) >= MAX_TOKENS;

  const closeCreate = () => {
    setCreating(false);
    create.reset();
  };

  return (
    <>
      <SettingsGroup
        title={m.accessTokens}
        action={
          <Button
            variant="primary"
            icon={<Plus size={16} />}
            disabled={!available || full}
            onClick={() => {
              revoke.reset();
              setCreating(true);
            }}
          >
            {m.newToken}
          </Button>
        }
      >
        <QueryContent query={tokens} loading={<Skeleton label={m.loadingTokens} lines={3} />}>
          {(data) => (
            <>
              {data.available ? null : <Notice tone="warning">{m.tokensUnavailable}</Notice>}
              {data.available && data.tokens.length >= MAX_TOKENS ? <Notice>{m.tokensLimit(MAX_TOKENS)}</Notice> : null}
              {data.tokens.length === 0 ? (
                <EmptyState icon={<KeyRound size={24} />} title={m.noTokens}>
                  {m.noTokensBody}
                </EmptyState>
              ) : (
                <TokenTable
                  tokens={data.tokens}
                  // 以列表取回的时刻为准判断是否过期：渲染保持纯函数，刷新列表时随之更新。
                  now={tokens.dataUpdatedAt}
                  busy={revoke.isPending}
                  onRevoke={(token) => {
                    revoke.reset();
                    setRevoking(token);
                  }}
                />
              )}
            </>
          )}
        </QueryContent>
      </SettingsGroup>
      <CreateTokenDialog
        open={creating}
        admin={admin}
        pending={create.isPending}
        error={create.isError ? create.error : null}
        created={create.data ?? null}
        onSubmit={(input) => create.mutate(input)}
        onClose={closeCreate}
      />
      <ConfirmDialog
        open={revoking !== null}
        title={m.revokeTitle(revoking?.name ?? "")}
        confirmLabel={m.revokeToken}
        pending={revoke.isPending}
        onConfirm={() => {
          if (revoking === null) return;
          const done = () => setRevoking(null);
          revoke.mutate({ id: revoking.id, name: revoking.name }, { onSuccess: done, onError: done });
        }}
        onCancel={() => setRevoking(null)}
      >
        <p>{m.revokeBody}</p>
      </ConfirmDialog>
    </>
  );
}
