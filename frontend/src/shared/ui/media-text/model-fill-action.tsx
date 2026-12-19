import { TextSearch } from "lucide-react";
import type { DescriptionModelControls } from "../../lib/use-description-model";
import { useMessages } from "../../i18n";
import { MediaIconButton } from "./media-icon-button";
import { mediaTextMessages } from "./messages";
import styles from "./model-fill-action.module.css";

/**
 * 介绍块管理员一行里的“模型补全”（艺人简介、专辑介绍共用），排在“添加”之后：
 * 整理模型与网页搜索没配好、或这一项不需要补（已有介绍、资料库还没查完）时不显示；
 * 可以补时是一个图标按钮；排进模型补全后图标停用，旁边写排队位置或“模型正在写”；模型没找到可靠资料而搁置时写出来。
 */
export function ModelFillAction({ controls }: { controls: DescriptionModelControls }) {
  const m = useMessages(mediaTextMessages);
  const { status, start, starting } = controls;
  if (status === null || !status.configured) return null;
  if (status.state === "none" && !status.can_start) return null;
  const note =
    status.state === "running"
      ? m.modelWriting
      : status.state === "queued"
        ? status.queue === null
          ? m.modelQueued
          : m.modelQueuedAt(status.queue.position, status.queue.total)
        : status.state === "shelved"
          ? m.modelShelved
          : null;
  return (
    <>
      <MediaIconButton label={m.modelFill} icon={<TextSearch size={14} aria-hidden="true" />} disabled={!status.can_start || starting} onClick={start} />
      {note === null ? null : (
        <span className={styles.note} role="status">
          {note}
        </span>
      )}
    </>
  );
}
