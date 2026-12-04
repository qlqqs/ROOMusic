import { useId } from "react";
import { FilterChip } from "../../../shared/ui";
import { ALBUM_PRIMARY_TYPES, ALBUM_SECONDARY_TYPES } from "../../catalog/format";
import { isPrimaryAlbumType, sortAlbumTypes } from "../field-draft";
import styles from "./album-type-input.module.css";
import { useMessages } from "../../../shared/i18n";
import { governanceMessages } from "../messages";

type AlbumTypeInputProps = {
  label: string;
  /** 选中的类型（主类型至多一个，副类型任意几个）。 */
  list: readonly string[];
  error: string | null;
  onChange: (list: string[]) => void;
};

/**
 * 专辑类型的选择：只能从 MusicBrainz 的类型表里选。主类型是下拉单选（可以不选），副类型是一排可按下的胶囊，
 * 按下即选中、再按一次取消。选择结果按规范顺序交出。
 */
export function AlbumTypeInput({ label, list, error, onChange }: AlbumTypeInputProps) {
  const m = useMessages(governanceMessages);
  const id = useId();
  const primaryId = `${id}-primary`;
  const secondaryId = `${id}-secondary`;
  const errorId = `${id}-error`;
  const primary = list.find(isPrimaryAlbumType) ?? "";
  const secondary = list.filter((type) => !isPrimaryAlbumType(type));
  const pickPrimary = (value: string) => onChange(sortAlbumTypes(value === "" ? secondary : [value, ...secondary]));
  const toggle = (type: string) => onChange(sortAlbumTypes(list.includes(type) ? list.filter((item) => item !== type) : [...list, type]));
  return (
    <fieldset className={styles.field} aria-describedby={error ? errorId : undefined}>
      <legend className={styles.label}>{label}</legend>
      <div className={styles.row}>
        <label htmlFor={primaryId} className={styles.sublabel}>
          {m.atPrimary}
        </label>
        <select id={primaryId} className={styles.select} value={primary} onChange={(event) => pickPrimary(event.target.value)}>
          <option value="">{m.atNone}</option>
          {ALBUM_PRIMARY_TYPES.map((type) => (
            <option key={type} value={type}>
              {type}
            </option>
          ))}
        </select>
      </div>
      <div className={styles.row}>
        <span id={secondaryId} className={styles.sublabel}>
          {m.atSecondary}
        </span>
        <div role="group" aria-labelledby={secondaryId} className={styles.chips}>
          {ALBUM_SECONDARY_TYPES.map((type) => (
            <FilterChip key={type} pressed={secondary.includes(type)} onClick={() => toggle(type)}>
              {type}
            </FilterChip>
          ))}
        </div>
      </div>
      {error ? (
        <p id={errorId} role="alert" className={styles.error}>
          {error}
        </p>
      ) : null}
    </fieldset>
  );
}
