import { FileAudio, Folder } from "lucide-react";
import styles from "./path-list.module.css";

type PathListProps = {
  paths: readonly string[];
  /** file：音频文件；folder：目录。 */
  kind?: "file" | "folder";
  /** 列表的读屏名，例如“归组冲突的文件”。 */
  label?: string;
};

/** 文件或目录路径：每行一个次要色图标加等宽字的路径，行间细线；长路径在任意处换行。 */
export function PathList({ paths, kind = "file", label }: PathListProps) {
  const Icon = kind === "file" ? FileAudio : Folder;
  return (
    <ul className={styles.list} aria-label={label}>
      {paths.map((path) => (
        <li key={path} className={styles.row}>
          <Icon className={styles.icon} size={15} aria-hidden="true" />
          <code className={styles.path}>{path}</code>
        </li>
      ))}
    </ul>
  );
}
