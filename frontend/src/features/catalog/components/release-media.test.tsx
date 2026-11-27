import { createMemoryHistory, createRootRoute, createRouter, RouterContextProvider } from "@tanstack/react-router";
import { act, fireEvent, render, screen, within } from "@testing-library/react";
import { useRef, useState } from "react";
import { TrackInfo } from "./track-info";
import { afterEach, beforeEach, describe, expect, it, vi } from "vitest";
import { albumGroup, mediaOf, releaseDetailOf } from "../../../test/catalog-data";
import { AlbumHeader } from "./album-header";
import { allCueTracks, ReleaseMedia } from "./release-media";

const media = mediaOf(albumGroup(1, { medium_count: 2, track_count: 3 }).representative);
const target = media[1]?.tracks[0];
if (target === undefined) throw new Error("定位夹具缺少第二张介质的曲目");
const track = target;
const locate = { trackId: track.id, token: "arrival-1" };
const row = () => screen.getByText(track.title).closest("li");

beforeEach(() => { vi.useFakeTimers(); });
afterEach(() => { vi.useRealTimers(); vi.restoreAllMocks(); });

function nextFrame() { act(() => { vi.advanceTimersToNextFrame(); }); }

describe("曲目定位", () => {
  it("跨介质定位：滚到目标、焦点落在行上，高亮 2.5 秒后消失但不丢焦点", () => {
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView");
    const onLocated = vi.fn();
    render(<ReleaseMedia media={media} albumArtist="" locate={locate} onLocated={onLocated} />);
    expect(row()?.hasAttribute("data-located")).toBe(true);
    expect(onLocated).toHaveBeenCalledWith("arrival-1");
    nextFrame();
    expect(document.activeElement).toBe(row());
    expect(row()?.getAttribute("tabindex")).toBe("-1");
    expect(scroll).toHaveBeenCalledExactlyOnceWith({ block: "center" });
    expect(scroll.mock.instances[0]).toBe(row());
    act(() => { vi.advanceTimersByTime(2483); });
    expect(row()?.hasAttribute("data-located")).toBe(true);
    act(() => { vi.advanceTimersByTime(1); });
    expect(row()?.hasAttribute("data-located")).toBe(false);
    expect(document.activeElement).toBe(row());
    expect(scroll).toHaveBeenCalledTimes(1);
  });

  it("同一到达在重绘、数据刷新、播放标记变化和高亮结束后都不再滚动或抢焦点", () => {
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView");
    const view = render(<><button>其他操作</button><ReleaseMedia media={media} albumArtist="" locate={locate} /></>);
    nextFrame();
    const other = screen.getByRole("button", { name: "其他操作" });
    act(() => other.focus());
    view.rerender(<><button>其他操作</button><ReleaseMedia media={structuredClone(media)} albumArtist="刷新艺人" locate={{ ...locate }} currentTrackId={track.id} currentTrackLabel="正在播放" /></>);
    nextFrame();
    act(() => { vi.advanceTimersByTime(3000); });
    expect(document.activeElement).toBe(other);
    expect(scroll).toHaveBeenCalledTimes(1);
    expect(row()?.hasAttribute("data-located")).toBe(false);
  });

  it("目标不在版本里时静默处理，不滚动、不移动焦点、不高亮", () => {
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView");
    const onLocated = vi.fn();
    const view = render(<button>其他操作</button>);
    const other = screen.getByRole("button", { name: "其他操作" });
    act(() => other.focus());
    view.rerender(<><button>其他操作</button><ReleaseMedia media={media} albumArtist="" locate={{ trackId: "absent", token: "arrival-2" }} onLocated={onLocated} /></>);
    nextFrame();
    expect(scroll).not.toHaveBeenCalled();
    expect(document.activeElement).toBe(other);
    expect(document.querySelector("[data-located]")).toBeNull();
    expect(screen.queryByRole("alert")).toBeNull();
    expect(onLocated).toHaveBeenCalledExactlyOnceWith("arrival-2");
  });

  it("新的到达 token 可以再次定位同一首曲目", () => {
    const scroll = vi.spyOn(Element.prototype, "scrollIntoView");
    const view = render(<ReleaseMedia media={media} albumArtist="" locate={locate} />);
    nextFrame();
    act(() => { vi.advanceTimersByTime(2500); });
    view.rerender(<ReleaseMedia media={media} albumArtist="" locate={{ ...locate, token: "arrival-2" }} />);
    nextFrame();
    expect(scroll).toHaveBeenCalledTimes(2);
    expect(document.activeElement).toBe(row());
    expect(row()?.hasAttribute("data-located")).toBe(true);
  });
});

describe("CUE 分轨标记", () => {
  const release = albumGroup(4, { medium_count: 1, track_count: 2 }).representative;
  const cue = { index_frames: 0, end_frames: 9000, start_seconds: 0, end_seconds: 120, isrc: null };

  function renderRelease(releaseMedia: ReturnType<typeof mediaOf>) {
    const router = createRouter({ routeTree: createRootRoute(), history: createMemoryHistory() });
    return render(
      <RouterContextProvider router={router}>
        <AlbumHeader release={release} detail={releaseDetailOf(release, { media: releaseMedia })} />
        <ReleaseMedia media={releaseMedia} albumArtist={release.artist} />
      </RouterContextProvider>,
    );
  }

  it("独立文件有 CUE 数据时，行内与整版概况均无分轨标记", () => {
    const physicalMedia = mediaOf(release, () => ({ source_kind: "flac_vorbis_comment", cue }));
    renderRelease(physicalMedia);

    expect(screen.queryByText("CUE 分轨")).toBeNull();
  });

  it("混合版本仅在虚拟轨的行内显示分轨标记", () => {
    const mixedMedia = mediaOf(release, (_medium, position) => ({
      title: position === 1 ? "独立文件" : "虚拟轨",
      source_kind: position === 1 ? "flac_vorbis_comment" : "cue_virtual",
      cue,
    }));
    renderRelease(mixedMedia);

    expect(screen.getAllByText("CUE 分轨")).toHaveLength(1);
    expect(screen.getByText("CUE 分轨").closest("li")).toBe(screen.getByText("虚拟轨").closest("li"));
  });

  it("全虚拟轨的版本在整版概况标记一次，曲目行省略标记", () => {
    const virtualMedia = mediaOf(release, () => ({ source_kind: "cue_virtual", cue }));
    renderRelease(virtualMedia);

    expect(screen.getAllByText("CUE 分轨")).toHaveLength(1);
    expect(within(screen.getByRole("list", { name: "概况" })).getByText("CUE 分轨")).toBeTruthy();
    expect(allCueTracks([])).toBe(false);
  });
});

describe("曲目艺人列", () => {
  const release = albumGroup(4, { track_count: 1 }).representative;
  const refs = [
    { artist_id: "a", name: "A", display_name: "A" },
    { artist_id: "b", name: "B", display_name: "B" },
  ] as const;

  it("单曲的艺人身份相同且次序相反时，署名写法不同也不增加艺人列", () => {
    const trackRefs = [refs[1], refs[0]].map((ref) => ({ ...ref, name: `${ref.name} 的别名` }));
    const single = mediaOf(release, () => ({ artist: "B 的别名;A 的别名", artist_refs: trackRefs, credits: [] }));
    render(<ReleaseMedia media={single} albumArtist="A / B" albumArtistRefs={refs} />);
    expect(screen.getByText("Track 01")).toBeTruthy();
    expect(screen.queryByText("艺人")).toBeNull();
    expect(screen.queryByText("艺人：")).toBeNull();
  });

  it("艺人身份有一个不同且署名文字相同时仍显示艺人列", () => {
    const trackRefs = [refs[0], { ...refs[1], artist_id: "another-b" }];
    const single = mediaOf(release, () => ({ artist: "A / B", artist_refs: trackRefs, credits: [] }));
    render(<ReleaseMedia media={single} albumArtist="A / B" albumArtistRefs={refs} />);
    expect(screen.getByText("艺人")).toBeTruthy();
    expect(screen.getByText("艺人：")).toBeTruthy();
  });
});

describe("曲目署名", () => {
  it("按细分分组，显示小提琴与作词，歌词里的混音工程师保留原写法", () => {
    const release = albumGroup(2, { track_count: 1 }).representative;
    const creditedMedia = mediaOf(release, () => ({
      credits: [
        { role: "lyricist", name: "方文山", detail: null },
        { role: "performer", name: "Hilary Hahn", detail: "violin" },
        { role: "performer", name: "Anne-Sophie Mutter", detail: "violin" },
        { role: "producer", name: "某某", detail: "mix" },
        { role: "producer", name: "欧姆", detail: "混音工程师" },
      ],
    }));
    function CreditedTracks() {
      const [selectedId, select] = useState<string | null>(null);
      const headingRef = useRef<HTMLHeadingElement>(null);
      const selected = creditedMedia.flatMap((medium) => medium.tracks).find((track) => track.id === selectedId);
      return <>
        <ReleaseMedia media={creditedMedia} albumArtist={release.artist} selectedTrackId={selectedId ?? undefined} onSelectTrack={select} />
        {selected === undefined ? null : <TrackInfo track={selected} place={{ disc: null, number: 1 }} albumArtist={release.artist} sharedCredits={new Set()} headingRef={headingRef} onClose={() => select(null)} />}
      </>;
    }
    render(<CreditedTracks />);
    expect(screen.queryByText("方文山")).toBeNull();
    fireEvent.click(screen.getByText("Track 01"));
    const info = within(screen.getByRole("region", { name: "曲目信息" }));
    for (const [label, names] of [["作词", "方文山"], ["小提琴", "Hilary Hahn、Anne-Sophie Mutter"], ["混音", "某某"], ["混音工程师", "欧姆"]] as const) {
      expect(info.getByText(label).nextElementSibling?.textContent).toBe(names);
    }
  });
});

describe("作品分组", () => {
  it("用作品小标题和组总时长归组，行内只显示乐章名并保留序号与时长", () => {
    const release = albumGroup(3, { medium_count: 1, track_count: 2 }).representative;
    const workTitle = "第五交响曲，Op. 67";
    const firstMovement = "I. Allegro con brio";
    const secondMovement = "II. Andante con moto";
    const workMedia = mediaOf(release, (_medium, position) => ({
      title: `${workTitle}: ${position === 1 ? firstMovement : secondMovement}`,
      duration_seconds: position === 1 ? 180 : 240,
      work: { index: 1, title: workTitle, movement: position === 1 ? firstMovement : secondMovement },
    }));
    render(<ReleaseMedia media={workMedia} albumArtist={release.artist} />);

    expect(screen.getAllByText(workTitle)).toHaveLength(1);
    expect(screen.getByText(workTitle).closest("p")?.textContent).toContain("7:00");
    const movements = screen.getByRole("list", { name: workTitle });
    const rows = within(movements).getAllByRole("listitem");
    expect(rows).toHaveLength(2);
    for (const [index, row] of rows.entries()) {
      expect(within(row).getByText(index === 0 ? firstMovement : secondMovement).textContent).toBe(index === 0 ? firstMovement : secondMovement);
      expect(within(row).getByText(String(index + 1)).textContent).toBe(String(index + 1));
      expect(within(row).getByText(index === 0 ? "3:00" : "4:00").textContent).toBe(index === 0 ? "3:00" : "4:00");
    }
    expect(screen.queryByText(`${workTitle}: ${firstMovement}`)).toBeNull();
    expect(screen.queryByText(`${workTitle}: ${secondMovement}`)).toBeNull();
  });
});

describe("双击播放与当前曲目", () => {
  const single = mediaOf(albumGroup(1, { medium_count: 1, track_count: 2 }).representative);
  const [first, second] = single[0]?.tracks ?? [];
  if (first === undefined || second === undefined) throw new Error("夹具缺少曲目");
  function view(play: (trackId: string) => void, options: { disabled?: boolean } = {}) {
    return render(<ReleaseMedia media={single} albumArtist="" renderTrackActions={(item) => <>
      <button type="button" data-track-play="" disabled={options.disabled === true} onClick={() => play(item.id)}>播放 {item.title}</button>
      <button type="button">更多 {item.title}</button>
      <a href="#artist">链接 {item.title}</a>
    </>} />);
  }
  const rowOf = (title: string) => {
    const found = screen.getByText(title, { exact: true }).closest("li");
    if (found === null) throw new Error("没有这一行");
    return found;
  };

  it("双击行里的文字等同于点这一行的播放按钮", () => {
    const play = vi.fn();
    view(play);
    fireEvent.doubleClick(screen.getByText(second.title, { exact: true }));
    expect(play).toHaveBeenCalledExactlyOnceWith(second.id);
  });

  it("双击行内的按钮或链接不播放", () => {
    const play = vi.fn();
    view(play);
    fireEvent.doubleClick(screen.getByRole("button", { name: `更多 ${first.title}` }));
    fireEvent.doubleClick(screen.getByRole("link", { name: `链接 ${first.title}` }));
    expect(play).not.toHaveBeenCalled();
  });

  it("播放按钮不可用时双击什么也不做；拖选了文字时不播放", () => {
    const play = vi.fn();
    const rendered = view(play, { disabled: true });
    fireEvent.doubleClick(screen.getByText(first.title, { exact: true }));
    expect(play).not.toHaveBeenCalled();
    rendered.unmount();
    view(play);
    vi.spyOn(window, "getSelection").mockReturnValue({ isCollapsed: false } as Selection);
    fireEvent.doubleClick(screen.getByText(first.title, { exact: true }));
    expect(play).not.toHaveBeenCalled();
  });

  it("双击的第二次按下不选中文字，按在控件上时不拦", () => {
    view(vi.fn());
    const row = rowOf(first.title);
    expect(fireEvent.mouseDown(screen.getByText(first.title, { exact: true }), { detail: 2 })).toBe(false);
    expect(fireEvent.mouseDown(screen.getByText(first.title, { exact: true }), { detail: 1 })).toBe(true);
    expect(fireEvent.mouseDown(within(row).getByRole("button", { name: `更多 ${first.title}` }), { detail: 2 })).toBe(true);
  });

  it("没有动作插槽时双击不做任何事，也不拦文字选择", () => {
    render(<ReleaseMedia media={single} albumArtist="" />);
    expect(fireEvent.mouseDown(screen.getByText(first.title, { exact: true }), { detail: 2 })).toBe(true);
  });

  it("当前曲目的曲目号换成音柱，只在播放时跳动；标记文字只给读屏", () => {
    const { rerender, container } = render(<ReleaseMedia media={single} albumArtist="" currentTrackId={first.id} currentTrackLabel="正在播放" currentTrackPlaying />);
    const current = rowOf(first.title);
    expect(current.hasAttribute("data-current")).toBe(true);
    const eq = current.querySelector("[aria-hidden='true'][data-playing]");
    expect(eq).not.toBeNull();
    expect(within(current).queryByText(String(first.position), { exact: true })).toBeNull();
    expect(within(rowOf(second.title)).getByText(String(second.position), { exact: true })).toBeTruthy();
    expect(within(current).getByText("正在播放")).toBeTruthy();
    rerender(<ReleaseMedia media={single} albumArtist="" currentTrackId={first.id} currentTrackLabel="已暂停" />);
    expect(container.querySelector("[data-playing]")).toBeNull();
    expect(within(rowOf(first.title)).getByText("已暂停")).toBeTruthy();
  });
});
