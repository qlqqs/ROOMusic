import type { ReactNode } from "react";
import { cx } from "../lib/class-names";
import { playOnDoubleClick, preventWordSelection } from "../lib/track-row-gestures";
import styles from "./data-table.module.css";

export type Column<Row> = {
  id: string;
  /** 列标题；窄屏堆叠成逐行卡片时，它是每个值前面的标签。 */
  header: string;
  /** 表头里显示的内容（例如全选复选框、只给读屏的文字）；不给时显示 header。 */
  headerContent?: ReactNode;
  cell: (row: Row) => ReactNode;
  /** 这一列是行的名称，渲染为行标题（th scope="row"）；窄屏堆叠时作为该行的标题。 */
  rowHeader?: boolean;
  /** 数字列：右对齐，使用等高等宽数字。 */
  numeric?: boolean;
  /** 窄屏堆叠时不显示标签（例如只有按钮的操作列）。 */
  hideLabelWhenStacked?: boolean;
  /** 窄屏堆叠时放在行标题同一行的右侧（曲目行的动作图标），不单独占一行。 */
  besideRowHeader?: boolean;
  /** 宽表里只占一行，过长末尾省略；cellTitle 给出悬停时看到的全文。省略的列应给 width（占表宽的比例），否则列宽分配不稳定。 */
  truncate?: boolean;
  /** 宽表里不换行（时间、短类别、按钮）：同一表里有长文字列时，短列不会被挤成一列一个字，剩下的宽度由长文字列吸收。 */
  nowrap?: boolean;
  width?: string;
  cellTitle?: (row: Row) => string | undefined;
  /** 窄屏堆叠时不带标签，与其他 secondary 列在行标题下合成一行淡色小字，用“·”隔开（曲目的“艺人 · 专辑”）。 */
  secondary?: boolean;
};

type DataTableProps<Row> = {
  /** 表格的可访问名称，不显示；区块标题已经可见时仍需要它，让读屏用户从表格导航里认出这张表。 */
  caption: string;
  columns: readonly Column<Row>[];
  rows: readonly Row[];
  /** 行的稳定标识（后端 ID），不用下标或显示内容。 */
  rowKey: (row: Row) => string;
  /** 曲目行：挂 data-context-row（行里的 TrackActions 据此接管右键菜单）；双击一行等同于点行里带 data-track-play 的播放按钮。 */
  contextRows?: boolean;
  /** 分段：相邻且同组的行放进同一个 tbody，组名是这一段的标题行（th scope="rowgroup"）。各段共用表头，列对齐。 */
  groupOf?: (row: Row) => string;
};

/** 按 groupOf 把相邻的同组行并成一段；没有分段时整张表一段、没有标题。 */
function segmentsOf<Row>(rows: readonly Row[], groupOf: ((row: Row) => string) | undefined): { title: string | null; rows: Row[] }[] {
  if (groupOf === undefined) return [{ title: null, rows: [...rows] }];
  const segments: { title: string; rows: Row[] }[] = [];
  for (const row of rows) {
    const title = groupOf(row);
    const last = segments.at(-1);
    if (last !== undefined && last.title === title) last.rows.push(row);
    else segments.push({ title, rows: [row] });
  }
  return segments;
}

/**
 * 紧凑数据表。宽度由容器决定而不是视口：容器不足 640px（窄屏，或带侧栏的中等视口）时每行堆叠成“标签：值”，
 * 不产生整页或局部的横向滚动。显式写出 ARIA 角色，是因为 Safari 在把表格元素改成块级显示后会丢掉表格语义。
 * 空列表由调用方显示空态，不渲染只有表头的空表。
 */
export function DataTable<Row>({ caption, columns, rows, rowKey, contextRows = false, groupOf }: DataTableProps<Row>) {
  const compound = columns.some((column) => column.secondary);
  return (
    <div className={styles.container}>
      <table className={cx(styles.table, compound && styles.compound)} role="table">
        <caption className={styles.caption}>{caption}</caption>
        <thead role="rowgroup">
          <tr role="row">
            {columns.map((column) => (
              <th key={column.id} scope="col" role="columnheader" className={cx(column.numeric && styles.numeric, column.besideRowHeader && styles.beside, column.nowrap && styles.nowrap)} style={column.width === undefined ? undefined : { width: column.width }}>
                {column.headerContent ?? column.header}
              </th>
            ))}
          </tr>
        </thead>
        {segmentsOf(rows, groupOf).map((segment) => (
        <tbody key={segment.title ?? ""} role="rowgroup">
          {segment.title === null ? null : (
            <tr role="row" className={styles.groupRow}>
              <th scope="rowgroup" role="rowheader" colSpan={columns.length}>
                {segment.title}
              </th>
            </tr>
          )}
          {segment.rows.map((row) => (
            <tr
              key={rowKey(row)}
              role="row"
              data-context-row={contextRows ? "" : undefined}
              onMouseDown={contextRows ? preventWordSelection : undefined}
              onDoubleClick={contextRows ? playOnDoubleClick : undefined}
            >
              {columns.map((column) => {
                const content = <div className={styles.value} title={column.cellTitle?.(row)}>{column.cell(row)}</div>;
                if (column.rowHeader) {
                  return (
                    <th key={column.id} scope="row" role="rowheader" className={cx(styles.rowHeader, column.truncate && styles.truncate, column.nowrap && styles.nowrap)}>
                      {content}
                    </th>
                  );
                }
                return (
                  <td
                    key={column.id}
                    role="cell"
                    data-label={column.hideLabelWhenStacked || column.secondary ? undefined : column.header}
                    className={cx(
                      column.numeric && styles.numeric,
                      column.hideLabelWhenStacked && styles.unlabeled,
                      column.besideRowHeader && styles.beside,
                      column.truncate && styles.truncate,
                      column.secondary && styles.secondary,
                      column.nowrap && styles.nowrap,
                    )}
                  >
                    {content}
                  </td>
                );
              })}
            </tr>
          ))}
        </tbody>
        ))}
      </table>
    </div>
  );
}
