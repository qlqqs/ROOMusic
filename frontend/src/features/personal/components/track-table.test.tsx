import { createMemoryHistory, createRootRoute, createRouter, RouterProvider } from "@tanstack/react-router";
import { fireEvent, render, screen, within } from "@testing-library/react";
import { expect, it, vi } from "vitest";
import { historyItem } from "../../../test/history-data";
import { CurrentTrackScope, TrackTable, TrackTableRow, type CurrentTrackMarker } from "./track-table";

const first = historyItem(1);
const second = historyItem(2);

function renderTable(marker: CurrentTrackMarker, onPlay: (title: string) => void) {
  const root = createRootRoute({
    component: () => (
      <CurrentTrackScope marker={marker}>
        <TrackTable label="收藏的曲目">
          {[first, second].map((track, index) => (
            <TrackTableRow
              key={track.track_id}
              track={track}
              number={index + 1}
              actions={<button type="button" data-track-play="" onClick={() => onPlay(track.title)}>{`播放 ${track.title}`}</button>}
            />
          ))}
        </TrackTable>
      </CurrentTrackScope>
    ),
  });
  render(<RouterProvider router={createRouter({ routeTree: root, history: createMemoryHistory({ initialEntries: ["/me/liked"] }) })} />);
}

const row = (title: string) => screen.getByRole("row", { name: new RegExp(title) });

it("双击曲目行等同于点它的播放按钮；在链接与按钮上双击不触发", async () => {
  const onPlay = vi.fn();
  renderTable({ trackId: undefined, label: undefined, playing: false }, onPlay);
  await screen.findByRole("table", { name: "收藏的曲目" });
  fireEvent.doubleClick(within(row(first.title)).getByRole("link"));
  expect(onPlay).not.toHaveBeenCalled();
  fireEvent.doubleClick(within(row(second.title)).getByRole("rowheader"));
  expect(onPlay).toHaveBeenCalledTimes(1);
  expect(onPlay).toHaveBeenLastCalledWith(second.title);
});

it("当前曲目的序号换成音柱、标题旁给读屏状态文字；其他行照常显示序号", async () => {
  renderTable({ trackId: first.track_id, label: "正在播放", playing: true }, vi.fn());
  await screen.findByRole("table", { name: "收藏的曲目" });
  const current = row(first.title);
  expect(current.getAttribute("data-current")).toBe("");
  expect(current.querySelector("[aria-hidden='true'][data-playing]")).not.toBeNull();
  expect(within(within(current).getByRole("rowheader")).getByText("正在播放")).toBeTruthy();
  expect(within(current).queryByText("1")).toBeNull();
  const other = row(second.title);
  expect(other.hasAttribute("data-current")).toBe(false);
  expect(within(other).getByText("2")).toBeTruthy();
});
