import { Check, PenLine, Plus, Star, Trash2, X } from "lucide-react";
import { type FormEvent, type KeyboardEvent, useEffect, useRef, useState } from "react";
import { Button, type MenuAction, useMenu, VisuallyHidden } from "../../../shared/ui";
import type { ArtistDetailDTO, ArtistNameDTO } from "../../artists";
import type { ArtistCommands } from "../hooks/use-artist-commands";
import styles from "./artist-name-actions.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

const targetOf = (detail: ArtistDetailDTO) => ({ id: detail.artist.id, name: detail.artist.name });

/**
 * 页头“又名”里的一个名字（管理员）：名字本身是按钮，点开菜单：
 * - 设为主名（任何写法或手动别名都可以，各处都显示这个名字）；
 * - 删除别名（只有手动别名，来自文件署名的写法不能删）。
 * 手动别名在名字后带一支小笔。都可以从操作记录撤销，不弹确认；结果提示在页头操作行下方。进行中时菜单项停用。
 * 主名改回自动选择在“更多”的“修改主名…”里。
 */
export function ArtistNameMenu({ name, detail, commands }: { name: ArtistNameDTO; detail: ArtistDetailDTO; commands: ArtistCommands }) {
  const m = useMessages(governanceMessages);
  const busy = commands.state.status === "pending";
  const artist = targetOf(detail);
  const revision = detail.revision;
  const manual = name.origin === "manual";
  const actions: MenuAction[] = [
    {
      id: "default",
      label: m.anSetMain,
      icon: <Star size={16} />,
      disabled: busy,
      onSelect: () => commands.submit({ kind: "rename", artist, revision, name: { mode: "set", name: name.name } }),
    },
  ];
  if (manual) {
    actions.push({
      id: "remove",
      label: m.anDeleteAlias,
      icon: <Trash2 size={16} />,
      danger: true,
      disabled: busy,
      onSelect: () => commands.submit({ kind: "alias_remove", artist, revision, aliasId: name.id, name: name.name }),
    });
  }
  const menu = useMenu({ label: name.name, actions, footer: manual ? m.anManualFooter : m.anFileFooter });
  return (
    <>
      <button type="button" className={styles.name} {...menu.triggerProps}>
        {name.name}
        {manual ? (
          <>
            <PenLine className={styles.manual} size={11} aria-hidden="true" />
            <VisuallyHidden>{m.anManualHidden}</VisuallyHidden>
          </>
        ) : null}
      </button>
      {menu.menu}
    </>
  );
}

/**
 * “又名”行尾的添加别名（管理员）：平时是一个加号（还没有别名时写出“添加别名”），点开在原处换成输入框，
 * 回车添加、Esc 或清空后离开就收起。别名只用于搜索与设为主名，不改任何署名。失败时保留输入，提示在页头操作行下方。
 */
export function ArtistAddName({ detail, commands, empty }: { detail: ArtistDetailDTO; commands: ArtistCommands; empty: boolean }) {
  const m = useMessages(governanceMessages);
  const [open, setOpen] = useState(false);
  const [name, setName] = useState("");
  const input = useRef<HTMLInputElement>(null);
  const opener = useRef<HTMLSpanElement>(null);
  const reopened = useRef(false);
  const pending = commands.state.status === "pending";
  const busy = commands.state.status === "pending" && commands.state.command.kind === "alias_add";

  useEffect(() => {
    if (open) input.current?.focus();
    else if (reopened.current) opener.current?.querySelector("button")?.focus();
  }, [open]);

  const close = () => {
    reopened.current = true;
    setName("");
    setOpen(false);
  };
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed === "" || pending) return;
    commands.submit({ kind: "alias_add", artist: targetOf(detail), revision: detail.revision, name: trimmed }, { onSucceeded: close });
  };
  const onKeyDown = (event: KeyboardEvent) => {
    if (event.key !== "Escape") return;
    event.preventDefault();
    close();
  };

  if (!open) {
    return (
      <span ref={opener} className={styles.opener}>
        {empty ? (
          <button type="button" className={styles.addText} onClick={() => setOpen(true)}>
            <Plus size={14} aria-hidden="true" />
            {m.anAddAlias}
          </button>
        ) : (
          <Button variant="icon" icon={<Plus size={14} />} label={m.anAddAlias} tooltip={m.anAddAliasTip} onClick={() => setOpen(true)} />
        )}
      </span>
    );
  }
  return (
    <form
      className={styles.form}
      onSubmit={submit}
      onKeyDown={onKeyDown}
      onBlur={(event) => {
        if (name.trim() === "" && !busy && !event.currentTarget.contains(event.relatedTarget)) close();
      }}
    >
      <input
        ref={input}
        className={styles.input}
        aria-label={m.anAddAlias}
        placeholder={m.anNewAlias}
        value={name}
        autoComplete="off"
        maxLength={1000}
        onChange={(event) => setName(event.target.value)}
      />
      <Button type="submit" variant="icon" icon={<Check size={14} />} label={m.add} busy={busy} disabled={name.trim() === "" || (pending && !busy)} />
      <Button variant="icon" icon={<X size={14} />} label={m.cancel} onClick={close} />
    </form>
  );
}
