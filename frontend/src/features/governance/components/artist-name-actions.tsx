import { Plus, RotateCcw, Star, Trash2 } from "lucide-react";
import { useState, type FormEvent } from "react";
import { Button, TextField } from "../../../shared/ui";
import type { ArtistDetailDTO, ArtistNameDTO } from "../../artists";
import type { ArtistCommands } from "../hooks/use-artist-commands";
import styles from "./artist-name-actions.module.css";

const targetOf = (detail: ArtistDetailDTO) => ({ id: detail.artist.id, name: detail.artist.name });

/**
 * 名字一行末尾的管理员操作（图标按钮，说法在悬停提示与读屏名里）：
 * - 不是默认名称的名字：“设为默认”（任何写法或手动别名都可以）；
 * - 手动别名且不是默认名称：“删除别名”（来自文件的写法不能删）；
 * - 默认名称是管理员选的：“改回自动选择”（取出现最多的写法）。
 * 都可以从操作记录撤销，不弹确认；结果提示在页头操作行下方。同一时刻只有一个命令，进行中时全部停用。
 */
export function ArtistNameActions({ name, detail, commands }: { name: ArtistNameDTO; detail: ArtistDetailDTO; commands: ArtistCommands }) {
  const busy = commands.state.status === "pending";
  const artist = targetOf(detail);
  const revision = detail.revision;
  if (name.is_display_name) {
    if (detail.name_source !== "manual") return null;
    return (
      <span className={styles.actions}>
        <Button
          variant="icon"
          icon={<RotateCcw size={14} />}
          label="改回自动选择默认名称"
          tooltip="改回自动选择（出现最多的写法）"
          disabled={busy}
          onClick={() => commands.submit({ kind: "rename", artist, revision, name: { mode: "auto" } })}
        />
      </span>
    );
  }
  return (
    <span className={styles.actions}>
      <Button
        variant="icon"
        icon={<Star size={14} />}
        label={`设为默认名称：${name.name}`}
        tooltip="设为默认名称（各处都显示这个名字）"
        disabled={busy}
        onClick={() => commands.submit({ kind: "rename", artist, revision, name: { mode: "set", name: name.name } })}
      />
      {name.origin === "manual" ? (
        <Button
          variant="icon"
          icon={<Trash2 size={14} />}
          label={`删除别名：${name.name}`}
          tooltip="删除这个手动别名"
          disabled={busy}
          onClick={() => commands.submit({ kind: "alias_remove", artist, revision, aliasId: name.id, name: name.name })}
        />
      ) : null}
    </span>
  );
}

/** 名字列表下方的“添加别名”：只用于搜索与默认名称，不改任何署名；空名字不提交，成功后清空。 */
export function ArtistAliasForm({ detail, commands }: { detail: ArtistDetailDTO; commands: ArtistCommands }) {
  const [name, setName] = useState("");
  const busy = commands.state.status === "pending" && commands.state.command.kind === "alias_add";
  const submit = (event: FormEvent) => {
    event.preventDefault();
    const trimmed = name.trim();
    if (trimmed === "") return;
    commands.submit({ kind: "alias_add", artist: targetOf(detail), revision: detail.revision, name: trimmed }, { onSucceeded: () => setName("") });
  };
  return (
    <form className={styles.form} onSubmit={submit}>
      <TextField
        label="添加别名"
        labelHidden
        placeholder="添加别名"
        value={name}
        autoComplete="off"
        maxLength={1000}
        onChange={(event) => setName(event.target.value)}
      />
      <Button type="submit" variant="icon" icon={<Plus size={16} />} label="添加别名" tooltip="添加别名（按它能搜到这位艺人，也可以设为默认名称）" busy={busy} disabled={name.trim() === "" || commands.state.status === "pending"} />
    </form>
  );
}
