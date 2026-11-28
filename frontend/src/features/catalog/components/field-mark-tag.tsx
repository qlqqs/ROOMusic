import { Bot, Globe, PencilLine, Wand } from "lucide-react";
import type { ReactNode } from "react";
import { useTooltip } from "../../../shared/ui";
import { fieldLayerOf, fieldLayerLabel, type FieldLayer, type FieldLayers } from "../format";
import styles from "./field-mark-tag.module.css";

const icons: Record<string, ReactNode> = {
  manual: <PencilLine size={12} />,
  external: <Globe size={12} />,
  model: <Bot size={12} />,
  program: <Wand size={12} />,
};

/**
 * 来源标记：显示的值来自人工修改、外部资料（如 MusicBrainz）、模型修正或程序推断时放一个小图标；扫描值不加标记。
 * 只有图标，文字是悬停提示，也是读屏名（role="img"）。
 */
export function FieldLayerMark({ layer }: { layer: FieldLayer }) {
  const label = fieldLayerLabel(layer);
  const tip = useTooltip(label);
  if (label === undefined) return null;
  return (
    <span className={styles.mark} data-layer={layer.layer} role="img" aria-label={label} {...tip.triggerProps}>
      <span aria-hidden="true">{icons[layer.layer]}</span>
      {tip.tooltip}
    </span>
  );
}

/** 按字段名取来源标记；没有显示层或是扫描值时不显示。 */
export function FieldMarkTag({ layers, field }: { layers: FieldLayers; field: string }) {
  const layer = fieldLayerOf(layers, field);
  return layer === undefined ? null : <FieldLayerMark layer={layer} />;
}

/** 字段有没有来源标记（决定要不要留出标记的位置）。 */
export function hasFieldMark(layers: FieldLayers, field: string): boolean {
  const layer = fieldLayerOf(layers, field);
  return layer !== undefined && fieldLayerLabel(layer) !== undefined;
}
