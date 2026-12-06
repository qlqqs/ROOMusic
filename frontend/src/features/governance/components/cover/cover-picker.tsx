import { Check, ImagePlus, Star, Upload } from "lucide-react";
import { useRef } from "react";
import { formatCount } from "../../../../shared/lib/number";
import { useMessages } from "../../../../shared/i18n";
import { useTooltip } from "../../../../shared/ui";
import { governanceMessages } from "../../messages";
import styles from "./cover-picker.module.css";

/** 网格里的一张图：key 唯一（附图是库根加路径），dir 是所在目录（分组用），local 是还没上传的本地图片。 */
export type CoverTile = { key: string; name: string; dir: string; dirLabel: string; width: number; height: number; src: string; local?: boolean };

type CoverPickerProps = {
  tiles: readonly CoverTile[];
  selected: string | null;
  /** 当前手动封面来自哪张附图：这张左上角标星。 */
  current: string | null;
  onSelect: (key: string) => void;
  /** 双击直接设定。 */
  onConfirm?: ((key: string) => void) | undefined;
  size?: "md" | "sm";
  /** 给了就在网格末尾放“上传图片”格子。 */
  onFile?: ((file: File) => void) | undefined;
};

/** 附图网格：每张是一个单选按钮，图在上、尺寸在下；文件名放进提示与读屏名。按目录分组，只有一个目录时不写目录名。 */
export function CoverPicker({ tiles, selected, current, onSelect, onConfirm, size = "md", onFile }: CoverPickerProps) {
  const m = useMessages(governanceMessages);
  const fileRef = useRef<HTMLInputElement>(null);
  const uploadTip = useTooltip(m.coverUploadHint);
  const dirs = [...new Set(tiles.map((tile) => tile.dir))];
  if (dirs.length === 0) dirs.push("");
  return (
    <div className={styles.groups} data-size={size}>
      {dirs.map((dir, index) => {
        const group = tiles.filter((tile) => tile.dir === dir);
        const label = group[0]?.dirLabel ?? "";
        return (
          <div key={dir} className={styles.group}>
            {dirs.length > 1 ? <p className={styles.dir}>{label}</p> : null}
            <div role="radiogroup" aria-label={dirs.length > 1 ? m.coverImagesIn(label) : m.coverFolderImages} className={styles.grid}>
              {group.map((tile) => (
                <TileButton key={tile.key} tile={tile} on={selected === tile.key} isCurrent={current === tile.key} onSelect={onSelect} onConfirm={onConfirm} />
              ))}
              {onFile !== undefined && index === 0 ? (
                <span className={styles.tile}>
                  <button type="button" className={styles.add} aria-label={m.coverUpload} {...uploadTip.triggerProps} onClick={() => fileRef.current?.click()}>
                    <ImagePlus size={22} strokeWidth={1.5} aria-hidden="true" />
                  </button>
                  {uploadTip.tooltip}
                  <span className={styles.dims} aria-hidden="true">
                    &nbsp;
                  </span>
                  <input
                    ref={fileRef}
                    className={styles.file}
                    type="file"
                    accept="image/jpeg,image/png,image/webp"
                    tabIndex={-1}
                    onChange={(event) => {
                      const file = event.target.files?.[0];
                      if (file !== undefined) onFile(file);
                      event.target.value = "";
                    }}
                  />
                </span>
              ) : null}
            </div>
          </div>
        );
      })}
    </div>
  );
}

type TileButtonProps = {
  tile: CoverTile;
  on: boolean;
  isCurrent: boolean;
  onSelect: (key: string) => void;
  onConfirm?: ((key: string) => void) | undefined;
};

/** 一张图的单选按钮；悬停提示显示文件名。 */
function TileButton({ tile, on, isCurrent, onSelect, onConfirm }: TileButtonProps) {
  const m = useMessages(governanceMessages);
  const tip = useTooltip(tile.local === true ? m.coverLocal : tile.name);
  const width = formatCount(tile.width);
  const height = formatCount(tile.height);
  return (
    <button
      type="button"
      role="radio"
      aria-checked={on}
      aria-label={m.coverTile(tile.local === true ? m.coverLocal : tile.name, width, height, isCurrent)}
      className={styles.tile}
      data-on={on ? "" : undefined}
      {...tip.triggerProps}
      onClick={() => onSelect(tile.key)}
      onDoubleClick={() => onConfirm?.(tile.key)}
    >
      <span className={styles.frame}>
        <img className={styles.image} src={tile.src} alt="" width={tile.width} height={tile.height} loading="lazy" decoding="async" />
        {on ? (
          <span className={styles.check} aria-hidden="true">
            <Check size={14} strokeWidth={2.5} />
          </span>
        ) : null}
        {tile.local === true ? (
          <span className={styles.current} aria-hidden="true">
            <Upload size={12} />
          </span>
        ) : isCurrent ? (
          <span className={styles.current} aria-hidden="true">
            <Star size={12} />
          </span>
        ) : null}
      </span>
      <span className={styles.dims}>
        {width} × {height}
      </span>
      {tip.tooltip}
    </button>
  );
}
