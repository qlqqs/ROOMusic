import { ArrowUp, CircleHelp, Folder } from "lucide-react";
import { useEffect, useRef, useState } from "react";
import { cx } from "../../../shared/lib/class-names";
import { Button, Skeleton, StatusTag } from "../../../shared/ui";
import type { FolderDeployment } from "../api/decoders";
import { folderPermissionIds } from "../api/endpoints";
import { useFolderListing } from "../hooks/use-folder-listing";
import styles from "./folder-browser.module.css";
import { useMessages } from "../../../shared/i18n";
import { libraryMessages } from "../messages";

type FolderBrowserProps = {
  id: string;
  /** 选中一个文件夹，得到它的绝对路径。 */
  onSelect: (path: string) => void;
  /** 只在这个目录之内浏览（选不扫描的子文件夹）：从目录本身开始，到目录本身就不能再往上，目录本身不能选。 */
  rootId?: string;
  /** 放在对话框里，占据正常的位置，不浮在其他内容上。 */
  inline?: boolean;
};

/**
 * 文件夹浏览器（添加目录、选不扫描的子文件夹）：添加目录时从 `/` 开始（这一层只列出挂载进来的文件夹；飞牛安装包列出共享文件夹与授权目录的完整路径；系统目录与程序自用目录不出现），
 * 点文件夹进入下一级，点“选择”选中；能不能选由服务端给出（`/` 本身不能选）。
 * 行内都是普通按钮（不是 listbox），Tab 顺序自然；进入新文件夹后焦点移到顶部的当前路径，读屏读出新位置。
 * 添加目录时底部有“找不到音乐文件夹？”，只写当前部署方式（飞牛、Docker）的做法：在起点和空文件夹里展开，其他位置收成一行，点开再看。
 */
export function FolderBrowser({ id, onSelect, rootId, inline = false }: FolderBrowserProps) {
  const m = useMessages(libraryMessages);
  const [current, setCurrent] = useState<string | null>(null);
  const listing = useFolderListing(current, rootId ?? null);
  const data = listing.data;
  const denied = listing.isError ? folderPermissionIds(listing.error) : null;
  const locationRef = useRef<HTMLParagraphElement>(null);
  // 只在用户换了文件夹之后移动焦点；刚打开时焦点留在路径框里。
  const navigated = useRef(false);
  useEffect(() => {
    if (navigated.current && data !== undefined) locationRef.current?.focus();
  }, [data]);
  const go = (path: string | null) => {
    navigated.current = true;
    setCurrent(path);
  };

  return (
    <div id={id} role={inline ? "group" : "dialog"} aria-label={m.chooseFolder} className={cx(styles.browser, inline && styles.inline)}>
      <div className={styles.header}>
        {data?.can_go_up === true ? <Button variant="icon" icon={<ArrowUp size={16} />} label={m.upOneLevel} onClick={() => go(data.parent)} /> : null}
        <p ref={locationRef} tabIndex={-1} className={styles.location}>
          {data === undefined ? (current ?? "") : data.path}
        </p>
        {data?.registered ? <StatusTag>{m.added}</StatusTag> : null}
        {data?.selectable === true ? (
          <Button aria-label={m.selectPath(data.path)} onClick={() => onSelect(data.path)}>
            {m.select}
          </Button>
        ) : null}
      </div>
      <div className={styles.body}>
        {listing.isError ? (
          <div className={styles.message}>
            {denied === null ? (
              <p>{m.cannotOpenFolder}</p>
            ) : (
              <div className={styles.reason}>
                <p>{m.folderPermissionDenied}</p>
                <p>
                  {denied.deployment === "fnos"
                    ? m.folderPermissionFnosHint
                    : denied.uid === "0"
                      ? m.folderPermissionRootHint
                      : m.folderPermissionHint(denied.uid, denied.gid)}
                </p>
              </div>
            )}
            {current === null ? null : <Button onClick={() => go(null)}>{m.backToStart}</Button>}
          </div>
        ) : data === undefined ? (
          <Skeleton label={m.loadingFolders} lines={3} />
        ) : data.items.length === 0 ? (
          <p className={styles.message}>{data.empty ? m.emptyFolder : m.noSubfolders}</p>
        ) : (
          <>
            <ul className={styles.list}>
              {data.items.map((item) => (
                <li key={item.path} className={styles.row}>
                  <button type="button" className={styles.folder} onClick={() => go(item.path)}>
                    <Folder size={16} aria-hidden="true" />
                    <span className={styles.name}>{item.name}</span>
                  </button>
                  {item.registered ? <StatusTag>{m.added}</StatusTag> : null}
                  {item.selectable ? (
                    <Button aria-label={m.selectPath(item.name)} onClick={() => onSelect(item.path)}>
                      {m.select}
                    </Button>
                  ) : null}
                </li>
              ))}
            </ul>
            {data.truncated ? (
              <p className={styles.message}>{rootId === undefined ? m.tooManyFoldersTypePath : m.tooManyFolders}</p>
            ) : null}
          </>
        )}
      </div>
      {rootId === undefined && data !== undefined ? <MissingFolderHint key={data.path} deployment={data.deployment} open={current === null || data.empty} /> : null}
    </div>
  );
}

/** 浏览器底部的“找不到音乐文件夹？”：换文件夹时按 key 重建，展开与否回到这一层的默认（起点与空文件夹展开）。 */
function MissingFolderHint({ deployment, open }: { deployment: FolderDeployment; open: boolean }) {
  const m = useMessages(libraryMessages);
  return (
    <details className={styles.hint} open={open}>
      <summary className={styles.hintTitle}>
        <CircleHelp size={14} aria-hidden="true" />
        {m.missingFolder}
      </summary>
      <p className={styles.hintText}>{deployment === "fnos" ? m.missingFolderFnos : m.missingFolderDocker}</p>
    </details>
  );
}
