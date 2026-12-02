import { fireEvent, render, screen, within } from "@testing-library/react";
import { describe, expect, it, vi } from "vitest";
import { DataTable, type Column } from "./data-table";
import styles from "./data-table.module.css";

type Row = { id: string; name: string; count: number };
const rows: Row[] = [
  { id: "a", name: "classical-a", count: 3 },
  { id: "b", name: "classical-b", count: 12 },
];
const columns: Column<Row>[] = [
  { id: "name", header: "目录", cell: (row) => row.name, rowHeader: true },
  { id: "count", header: "数量", cell: (row) => row.count, numeric: true },
  { id: "action", header: "操作", cell: (row) => <button type="button">处理 {row.name}</button>, hideLabelWhenStacked: true },
];

describe("DataTable", () => {
  it("besideRowHeader 只给动作列添加同行布局标记，保留行标题语义", () => {
    const besideColumns = columns.map((column) => column.id === "action" ? { ...column, besideRowHeader: true } : column);
    render(<DataTable caption="目录列表" columns={besideColumns} rows={rows} rowKey={(row) => row.id} />);
    const action = screen.getByRole("button", { name: "处理 classical-a" }).closest("td");
    expect(action?.className.split(" ")).toContain(styles.beside);
    expect(screen.getByRole("rowheader", { name: "classical-a" }).getAttribute("scope")).toBe("row");
  });

  it("用 caption 作为表格名称，列标题与行标题有对应语义", () => {
    render(<DataTable caption="目录列表" columns={columns} rows={rows} rowKey={(row) => row.id} />);
    const table = screen.getByRole("table", { name: "目录列表" });
    expect(within(table).getAllByRole("columnheader").map((header) => header.textContent)).toEqual(["目录", "数量", "操作"]);
    expect(within(table).getAllByRole("rowheader").map((header) => header.textContent)).toEqual(["classical-a", "classical-b"]);
    expect(within(table).getAllByRole("row")).toHaveLength(3);
  });

  it("每个值都带标签（窄屏堆叠时显示），只有按钮的列不带", () => {
    render(<DataTable caption="目录列表" columns={columns} rows={rows} rowKey={(row) => row.id} />);
    const cells = screen.getAllByRole("cell");
    expect(cells[0]?.getAttribute("data-label")).toBe("数量");
    expect(cells[1]?.getAttribute("data-label")).toBeNull();
    expect(within(cells[1] as HTMLElement).getByRole("button", { name: "处理 classical-a" })).toBeTruthy();
  });

  it("按行标识生成行，行内容与数据一一对应", () => {
    render(<DataTable caption="目录列表" columns={columns} rows={rows} rowKey={(row) => row.id} />);
    const dataRows = screen.getAllByRole("row").slice(1);
    expect(within(dataRows[1] as HTMLElement).getByText("12")).toBeTruthy();
  });

  it("headerContent 替换表头里显示的内容，header 仍是窄屏堆叠时的标签", () => {
    const custom = columns.map((column) => column.id === "count" ? { ...column, headerContent: <input type="checkbox" aria-label="全选" /> } : column);
    render(<DataTable caption="目录列表" columns={custom} rows={rows} rowKey={(row) => row.id} />);
    const headers = screen.getAllByRole("columnheader");
    expect(within(headers[1] as HTMLElement).getByRole("checkbox", { name: "全选" })).toBeTruthy();
    expect(headers[1]?.textContent).toBe("");
    expect(headers[0]?.textContent).toBe("目录");
    expect(screen.getAllByRole("cell")[0]?.getAttribute("data-label")).toBe("数量");
  });

  it("曲目行（contextRows）双击等同于点行里的播放按钮；在按钮上双击、普通表格双击都不触发", () => {
    const play = vi.fn();
    const trackColumns: Column<Row>[] = [
      { id: "name", header: "标题", cell: (row) => row.name, rowHeader: true },
      { id: "play", header: "操作", cell: (row) => <button type="button" data-track-play="" onClick={() => play(row.id)}>播放 {row.name}</button>, hideLabelWhenStacked: true },
    ];
    const view = render(<DataTable caption="曲目" columns={trackColumns} rows={rows} rowKey={(row) => row.id} contextRows />);
    fireEvent.doubleClick(screen.getByRole("button", { name: "播放 classical-a" }));
    expect(play).toHaveBeenCalledTimes(0);
    fireEvent.doubleClick(screen.getByRole("rowheader", { name: "classical-b" }));
    expect(play).toHaveBeenCalledTimes(1);
    expect(play).toHaveBeenLastCalledWith("b");
    view.unmount();
    render(<DataTable caption="曲目" columns={trackColumns} rows={rows} rowKey={(row) => row.id} />);
    fireEvent.doubleClick(screen.getByRole("rowheader", { name: "classical-a" }));
    expect(play).toHaveBeenCalledTimes(1);
  });
});
