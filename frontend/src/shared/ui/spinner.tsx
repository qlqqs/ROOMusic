import { LoaderCircle } from "lucide-react";
import styles from "./spinner.module.css";

/** 进行中的转圈。给 label 时是带名字的图像（单独表示状态），不给时只是装饰（旁边已有文字）。 */
export function Spinner({ size = 16, label }: { size?: number; label?: string }) {
  return label === undefined ? (
    <LoaderCircle className={styles.spinner} size={size} aria-hidden="true" />
  ) : (
    <LoaderCircle className={styles.spinner} size={size} role="img" aria-label={label} />
  );
}
