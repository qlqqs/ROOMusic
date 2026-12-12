import { Ban, CirclePause, Folder, FolderMinus, FolderPen, MoreHorizontal, RotateCcw, Trash2 } from "lucide-react";
import { type MenuAction, MenuButton, StatusTag } from "../../../shared/ui";
import type { RootDTO, RootListItemDTO } from "../api/decoders";
import { RootTagWriteback } from "./root-tag-writeback";
import { RootWatchMode } from "./root-watch-mode";
import styles from "./root-table.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

type RootTableProps = {
  roots: readonly RootListItemDTO[];
  /** 有命令在进行中：改路径、停用、恢复与移除暂时不可选，同一时刻只有一个目录命令。 */
  busy: boolean;
  onDisable: (root: RootDTO) => void;
  onRestore: (root: RootDTO) => void;
  onRemove: (root: RootListItemDTO) => void;
  onEditExclusions: (root: RootDTO) => void;
  onRelocate: (root: RootDTO) => void;
};

/** 只有停用的目录有状态标签：正常扫描的目录是常态，每行都写“启用”只是噪声。 */
function RootStatusTag({ status }: { status: RootDTO["status"] }) {
  const m = useMessages(libraryMessages);
  return status === "active" ? null : (
    <StatusTag tone="outline" icon={<CirclePause size={14} />}>
      {m.disabled}
    </StatusTag>
  );
}

/**
 * 音乐目录列表：每个目录一行——文件夹图标、目录名（接口只给路径的最后一段，不显示服务器路径）与其下的曲目数、监听方式（实时监听或定时扫描及其间隔）、
 * 是否允许写入文件标签（切换按钮；只读目录是带锁的图标）、停用时的状态，
 * 行尾“更多”菜单里是不扫描的文件夹、改路径与停用/恢复；已停用的目录多一项“移除目录”，排在最后、与其他项分段。
 * 停用与移除要确认，恢复直接执行；改路径与不扫描的文件夹在对话框里设置。只有先停用才能移除，正常扫描的目录没有这一项。
 */
export function RootTable({ roots, busy, onDisable, onRestore, onRemove, onEditExclusions, onRelocate }: RootTableProps) {
  const m = useMessages(libraryMessages);
  return (
    <ul className={styles.list} aria-label={m.rootList} data-settings-flush="">
      {roots.map((root) => {
        const actions: MenuAction[] = [
          { id: "exclusions", label: m.exclusionsMenu, icon: <FolderMinus size={16} />, onSelect: () => onEditExclusions(root) },
          { id: "relocate", label: m.relocateMenu, icon: <FolderPen size={16} />, disabled: busy, onSelect: () => onRelocate(root) },
          ...(root.status === "active"
            ? [{ id: "disable", label: m.disableRoot, icon: <Ban size={16} />, disabled: busy, danger: true, onSelect: () => onDisable(root) }]
            : [
                { id: "restore", label: m.restoreRoot, icon: <RotateCcw size={16} />, disabled: busy, onSelect: () => onRestore(root) },
                { id: "remove", label: m.removeRoot, icon: <Trash2 size={16} />, disabled: busy, danger: true, onSelect: () => onRemove(root) },
              ]),
        ];
        return (
          <li key={root.id} className={styles.row}>
            <Folder className={styles.icon} size={18} aria-hidden="true" />
            <span className={styles.text}>
              <span className={styles.name}>{root.name}</span>
              <span className={styles.count}>{m.trackCount(root.track_count)}</span>
            </span>
            <span className={styles.watch}>
              <RootWatchMode root={root} />
            </span>
            <span className={styles.writeback}>
              <RootTagWriteback root={root} />
            </span>
            <span className={styles.status}>
              <RootStatusTag status={root.status} />
            </span>
            <MenuButton iconOnly icon={<MoreHorizontal size={18} />} label={m.rootActions(root.name)} actions={actions} />
          </li>
        );
      })}
    </ul>
  );
}
