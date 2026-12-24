import { BookmarkPlus, Ellipsis, PenLine, Plus, Trash2 } from "lucide-react";
import { type FormEvent, useId, useRef, useState } from "react";
import { formatDate, formatDateTime } from "../../../shared/lib/time";
import { Button, ConfirmDialog, DialogBody, DialogFooter, DialogHeader, EmptyState, FailureNotice, MenuButton, ModalDialog, Notice, QueryContent, SettingsGroup, Skeleton, useMutationToast } from "../../../shared/ui";
import type { MemoryDTO } from "../api/decoders";
import { useClearMemories, useCreateMemory, useDeleteMemory, useMemories, useUpdateMemory } from "../hooks/use-memories";
import { defaultStewardName } from "../hooks/use-steward-settings";
import styles from "./settings.module.css";
import { messagesFor, useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";
import { PRIVATE_PROPS } from "../../../shared/diagnostics";

/** 字数按 Unicode 字符计（与后端的上限一致），首尾空白不算。 */
const characters = (text: string) => [...text.trim()].length;

/** 新增、修改的失败。上限的数字取自列表，随失败一起说明。 */
function memoryFailureMessages(limit: number, maxLength: number): Readonly<Record<string, string>> {
  const m = messagesFor(stewardMessages);
  return {
    invalid_input: m.memInvalid(maxLength),
    memory_limit_reached: m.memLimit(limit),
    not_found: m.memNotFound,
    steward_disabled: m.memDisabled,
  };
}

const deleteFailureMessages: Readonly<Record<string, string>> = { get not_found() { return messagesFor(stewardMessages).memNotFound; } };

type Editing = { kind: "new" } | { kind: "edit"; memory: MemoryDTO };

/**
 * 设置页 Agent 栏目里“记忆”一组（C10）：管家在对话里按你的要求记下的、或你在这里手动添加的内容，每次对话都放进发给模型的提示里。
 * 列表按更新时间倒序，可以添加、修改、删除与全部清除（先确认）；标题旁是条数与上限，全部清除在更多菜单里。
 * readOnly：管理员关闭了成员使用管家，成员只能查看与删除。记忆的内容来自用户或模型，只按文字显示。
 */
export function AgentMemories({ readOnly }: { readOnly: boolean }) {
  const m = useMessages(stewardMessages);
  const memories = useMemories();
  const create = useCreateMemory();
  const update = useUpdateMemory();
  const remove = useDeleteMemory();
  const clear = useClearMemories();
  useMutationToast(remove, { failure: { title: m.deleteFailed, messages: deleteFailureMessages } });
  useMutationToast(clear, { failure: { title: m.clearFailed } });
  const [editing, setEditing] = useState<Editing | null>(null);
  const [removing, setRemoving] = useState<MemoryDTO | null>(null);
  const [clearing, setClearing] = useState(false);
  const listId = useId();
  const data = memories.data;
  const full = data !== undefined && data.items.length >= data.limit;
  const empty = data === undefined || data.items.length === 0;

  const openEditor = (next: Editing) => {
    create.reset();
    update.reset();
    remove.reset();
    clear.reset();
    setEditing(next);
  };
  const save = (content: string) => {
    const done = () => setEditing(null);
    if (editing?.kind === "edit") update.mutate({ id: editing.memory.id, content }, { onSuccess: done });
    else create.mutate(content, { onSuccess: done });
  };
  const saving = editing?.kind === "edit" ? update : create;

  return (
    <>
      <SettingsGroup
        title={m.memories}
        status={data === undefined ? null : <span className={styles.muted}>{m.memCount(data.items.length, data.limit)}</span>}
        action={
          <div className={styles.actions}>
            <Button variant="primary" icon={<Plus size={16} />} disabled={readOnly || data === undefined || full} onClick={() => openEditor({ kind: "new" })}>
              {m.addMemory}
            </Button>
            <MenuButton
              iconOnly
              icon={<Ellipsis size={16} />}
              label={m.memoryActions}
              disabled={empty || clear.isPending}
              actions={[
                {
                  id: "clear",
                  label: m.clearAll,
                  icon: <Trash2 size={16} />,
                  danger: true,
                  onSelect: () => {
                    clear.reset();
                    setClearing(true);
                  },
                },
              ]}
            />
          </div>
        }
      >
        {readOnly ? <Notice tone="warning">{m.memReadOnly(defaultStewardName())}</Notice> : null}
        <QueryContent query={memories} loading={<Skeleton label={m.memLoading} lines={3} />}>
          {(list) => (
            <>
              {!readOnly && list.items.length >= list.limit ? <Notice>{m.memFull(list.limit)}</Notice> : null}
              {list.items.length === 0 ? (
                <EmptyState icon={<BookmarkPlus size={24} />} title={m.noMemories}>
                  {m.memEmpty(defaultStewardName())}
                </EmptyState>
              ) : (
                <ul className={styles.memories} aria-label={m.memories} data-settings-flush="">
                  {list.items.map((memory) => (
                    <li key={memory.id} className={styles.memory}>
                      <p id={`${listId}-${memory.id}`} className={styles.memoryText} {...PRIVATE_PROPS}>
                        {memory.content}
                      </p>
                      <time className={styles.memoryDate} dateTime={memory.updated_at} title={m.updatedAt(formatDateTime(memory.updated_at))}>
                        {formatDate(memory.updated_at)}
                      </time>
                      <span className={styles.memoryActions}>
                        {readOnly ? null : <Button variant="icon" icon={<PenLine size={16} />} label={m.editEllipsis} aria-describedby={`${listId}-${memory.id}`} onClick={() => openEditor({ kind: "edit", memory })} />}
                        <Button
                          variant="icon"
                          icon={<Trash2 size={16} />}
                          label={m.deleteEllipsis}
                          aria-describedby={`${listId}-${memory.id}`}
                          disabled={remove.isPending}
                          onClick={() => {
                            remove.reset();
                            setRemoving(memory);
                          }}
                        />
                      </span>
                    </li>
                  ))}
                </ul>
              )}
            </>
          )}
        </QueryContent>
      </SettingsGroup>
      {/* 每次打开都是新的表单。 */}
      {editing === null || data === undefined ? null : (
        <MemoryDialog
          initial={editing.kind === "edit" ? editing.memory.content : ""}
          title={editing.kind === "edit" ? m.editMemory : m.addMemory}
          maxLength={data.max_length}
          pending={saving.isPending}
          error={saving.isError ? saving.error : null}
          messages={memoryFailureMessages(data.limit, data.max_length)}
          onClose={() => setEditing(null)}
          onSubmit={save}
        />
      )}
      <ConfirmDialog
        open={removing !== null}
        title={m.deleteMemory}
        confirmLabel={m.delete}
        pending={remove.isPending}
        onCancel={() => setRemoving(null)}
        onConfirm={() => {
          if (removing === null) return;
          const done = () => setRemoving(null);
          remove.mutate(removing.id, { onSuccess: done, onError: done });
        }}
      >
        <p className={styles.memoryText} {...PRIVATE_PROPS}>{removing?.content}</p>
        <p>{m.memDeleteBody(defaultStewardName())}</p>
      </ConfirmDialog>
      <ConfirmDialog
        open={clearing}
        title={m.clearAllMemories}
        confirmLabel={m.clearAllConfirm}
        pending={clear.isPending}
        onCancel={() => setClearing(false)}
        onConfirm={() => {
          const done = () => setClearing(false);
          clear.mutate(undefined, { onSuccess: done, onError: done });
        }}
      >
        <p>
          {m.memClearBody(data?.items.length ?? 0, defaultStewardName())}
        </p>
      </ConfirmDialog>
    </>
  );
}

function MemoryDialog({
  initial,
  title,
  maxLength,
  pending,
  error,
  messages,
  onClose,
  onSubmit,
}: {
  initial: string;
  title: string;
  maxLength: number;
  pending: boolean;
  error: unknown;
  messages: Readonly<Record<string, string>>;
  onClose: () => void;
  onSubmit: (content: string) => void;
}) {
  const m = useMessages(stewardMessages);
  const titleId = useId();
  const fieldId = useId();
  const counterId = useId();
  const field = useRef<HTMLTextAreaElement>(null);
  const [value, setValue] = useState(initial);
  const length = characters(value);
  const tooLong = length > maxLength;
  const unchanged = value.trim() === initial.trim();
  const submit = (event: FormEvent) => {
    event.preventDefault();
    if (length === 0 || tooLong || unchanged) return;
    onSubmit(value.trim());
  };
  const close = () => {
    if (!pending) onClose();
  };
  return (
    <ModalDialog open titleId={titleId} initialFocus={field} size="sm" onRequestClose={close}>
      <form onSubmit={submit} noValidate>
        <DialogHeader titleId={titleId} title={title} onClose={close} closeDisabled={pending} />
        <DialogBody>
          <label htmlFor={fieldId} className={styles.fieldLabel}>
            {m.content}
          </label>
          <textarea
            ref={field}
            id={fieldId}
            className={styles.textarea}
            {...PRIVATE_PROPS}
            value={value}
            rows={4}
            aria-describedby={counterId}
            aria-invalid={tooLong ? true : undefined}
            onChange={(event) => setValue(event.target.value)}
          />
          <p id={counterId} className={tooLong ? styles.over : styles.muted}>
            {m.charCount(length, maxLength)}
            {tooLong ? m.overLimit : ""}
          </p>
          <p className={styles.muted}>{m.memPrivacy}</p>
          {error === null ? null : <FailureNotice error={error} context="write" title={m.saveFailed} messages={messages} />}
        </DialogBody>
        <DialogFooter>
          <Button onClick={close} disabled={pending}>
            {m.cancel}
          </Button>
          <Button type="submit" variant="primary" busy={pending} disabled={length === 0 || tooLong || unchanged}>
            {m.save}
          </Button>
        </DialogFooter>
      </form>
    </ModalDialog>
  );
}
