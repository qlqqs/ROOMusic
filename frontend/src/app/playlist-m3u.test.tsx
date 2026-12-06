import { act, fireEvent, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { beforeEach, expect, it, vi } from "vitest";
import { decodePlaylistImported } from "../features/personal/api/decoders";
import { sampleBody } from "../test/api-samples";
import { deferred } from "../test/deferred";
import { installFakeApi, installFakeSession } from "../test/fake-api";
import { installPersonalApi } from "../test/fake-personal";
import { historyItem } from "../test/history-data";
import { jsonResponse, sampleResponse } from "../test/http";
import { seedPersonalTracks, seedPlaylist } from "../test/personal-data";
import { renderApp } from "../test/render-app";

const playlistsPath = "/api/v1/me/playlists";
const pagePath = "/me/playlists";
const owner = "00000000-0000-4000-8000-000000000003";
const matchingM3U = "#EXTM3U\n#PLAYLIST:合成导入\npersonal-0.flac\npersonal-0.flac\n不存在.flac\n";
const importedSample = decodePlaylistImported(sampleBody("playlists/import"));

type Upload = { method: string; path: string; headers: Headers; file: File };

function installPlaylistUploads(respond: (request: Upload) => Response | Promise<Response>) {
  const uploads: Upload[] = [];
  class PlaylistRequest extends EventTarget {
    method = "";
    path = "";
    status = 0;
    headers = new Headers();
    responseHeaders = new Headers();
    responseText = "";

    open(method: string, path: string) {
      this.method = method;
      this.path = path;
    }

    setRequestHeader(name: string, value: string) {
      this.headers.set(name, value);
    }

    getResponseHeader(name: string) {
      return this.responseHeaders.get(name);
    }

    send(file: File) {
      const request = { method: this.method, path: this.path, headers: this.headers, file };
      uploads.push(request);
      void (async () => {
        try {
          const response = await respond(request);
          this.status = response.status;
          this.responseHeaders = response.headers;
          this.responseText = await response.text();
          this.dispatchEvent(new Event("load"));
        } catch {
          this.dispatchEvent(new Event("error"));
        }
      })();
    }
  }
  vi.stubGlobal("XMLHttpRequest", PlaylistRequest);
  return uploads;
}

function setup() {
  const api = installFakeApi();
  const session = installFakeSession(api, { current: "listener" });
  return installPersonalApi(api, { session });
}

async function selectPlaylists(user: ReturnType<typeof userEvent.setup>, ...files: File[]) {
  await screen.findByText("还没有歌单");
  const button = within(screen.getByRole("main")).getByRole("button", { name: "导入歌单" });
  const input = document.querySelector<HTMLInputElement>('input[type="file"][accept*=".m3u8"]');
  if (input === null) throw new Error("找不到 M3U 歌单文件输入框");
  const openPicker = vi.spyOn(input, "click");
  try {
    await user.click(button);
    expect(openPicker).toHaveBeenCalledOnce();
  } finally {
    openPicker.mockRestore();
  }
  expect(input.multiple).toBe(true);
  await user.upload(input, files);
}

function dragFiles(...files: File[]) {
  const dataTransfer = { types: ["Files"], files, dropEffect: "none" };
  fireEvent.dragEnter(window, { dataTransfer });
  fireEvent.dragOver(window, { dataTransfer });
  return () => fireEvent.drop(window, { dataTransfer });
}

beforeEach(() => sessionStorage.clear());

it("逐个导入选中的 M3U 文件，播报进度、匹配结果和 422 汇总", async () => {
  setup();
  const response = deferred<Response>();
  const { playlist } = importedSample;
  const unmatched = [
    { line: 10_005, text: "/归档/现场/不存在.flac" },
    { line: 10_006, text: "https://radio.example.test/stream" },
  ];
  const success = {
    playlist: { ...playlist, track_count: 10_000 },
    stats: { imported: 10_000, by_path: 9_999, by_name: 1, duplicates: 1, over_limit: 1, unmatched_total: 2 },
    unmatched,
  };
  const first = new File(["#EXTM3U\n不存在.flac\n"], "找不到.m3u");
  const second = new File([
    "#EXTM3U\n#PLAYLIST:合成导入\n",
    Array.from({ length: 9_999 }, (_, index) => `曲库/曲目-${index + 1}.flac\n`).join(""),
    "#EXTINF:180,合成艺人 - 试音\n异地/按歌名.flac\n曲库/曲目-1.flac\n",
    ...unmatched.map(({ text }) => `${text}\n`),
    "曲库/超限.flac\n",
  ], "周末 精选.m3u8");
  const uploads = installPlaylistUploads(({ file }) => file === first ? response.promise : jsonResponse(201, success));
  const user = userEvent.setup();
  renderApp({ path: pagePath });
  await selectPlaylists(user, first, second);
  const dialog = within(await screen.findByRole("dialog", { name: "导入歌单" }));
  expect(uploads.map(({ file }) => file)).toEqual([first]);
  expect(dialog.getByText(first.name)).toBeTruthy();
  expect(dialog.getByText(second.name)).toBeTruthy();
  expect(dialog.getByRole("img", { name: "等待导入" })).toBeTruthy();
  expect(dialog.getByRole("status").textContent).toBe("正在导入 1 / 2");
  expect(dialog.getByRole<HTMLButtonElement>("button", { name: "完成" }).disabled).toBe(true);

  await act(async () => response.resolve(sampleResponse("playlists/import-empty")));
  expect(await dialog.findByText("曲库中找不到这份歌单里的任何曲目，未创建歌单。")).toBeTruthy();
  expect(dialog.queryByRole("button", { name: "重试" })).toBeNull();
  expect(await dialog.findByRole("img", { name: "《合成导入》的匹配结果：已导入 10,000 首，共 10,003 项" })).toBeTruthy();
  expect(dialog.getByRole("status").textContent).toBe("已新建 1 个歌单，共 10,000 首，1 个文件未导入");
  expect(dialog.getByRole("link", { name: playlist.name }).getAttribute("href")).toBe(`${pagePath}/${playlist.id}`);
  expect(dialog.getByText("10000").getAttribute("aria-hidden")).toBe("true");
  expect(dialog.getByText(second.name)).toBeTruthy();
  expect(dialog.getByText("1 首按歌名对上")).toBeTruthy();
  expect(dialog.getByText("1 项重复已跳过")).toBeTruthy();
  expect(dialog.getByText("1 首超出 10,000 首上限，未导入")).toBeTruthy();
  const disclosure = dialog.getByRole("button", { name: "2 项未找到", expanded: false });
  expect(dialog.queryByRole("list", { name: "未找到的条目" })).toBeNull();
  await user.click(disclosure);
  expect(dialog.getByRole("button", { name: "2 项未找到", expanded: true })).toBe(disclosure);
  const lines = within(dialog.getByRole("list", { name: "未找到的条目" })).getAllByRole("listitem");
  const [fileLine, webLine] = lines;
  if (lines.length !== 2 || fileLine === undefined || webLine === undefined) throw new Error("应展示文件路径和网络地址各一条");
  expect(within(fileLine).getByText("不存在.flac")).toBeTruthy();
  expect(within(fileLine).getByText("/归档/现场/")).toBeTruthy();
  expect(within(fileLine).getByText("第 10,005 行")).toBeTruthy();
  expect(within(webLine).getByText("https://radio.example.test/stream")).toBeTruthy();
  expect(within(webLine).getByText("网络地址，不能导入")).toBeTruthy();
  expect(within(webLine).getByText("第 10,006 行")).toBeTruthy();

  expect(uploads.map(({ file, method, path, headers }) => {
    const url = new URL(path, window.location.origin);
    return { file, method, path: url.pathname, filename: url.searchParams.get("filename"), contentType: headers.get("Content-Type") };
  })).toEqual([first, second].map((file) => ({
    file, method: "POST", path: `${playlistsPath}/import`, filename: file.name, contentType: "application/octet-stream",
  })));
  const keys = uploads.map(({ headers }) => headers.get("Idempotency-Key"));
  expect(keys).toEqual([expect.any(String), expect.any(String)]);
  expect(new Set(keys).size).toBe(2);
  await user.click(dialog.getByRole("button", { name: "完成" }));
  expect(screen.queryByRole("dialog", { name: "导入歌单" })).toBeNull();
});

it("上传结果不确定后重试使用同一个文件和 Idempotency-Key", async () => {
  setup();
  let attempts = 0;
  const uploads = installPlaylistUploads(() => {
    attempts += 1;
    if (attempts === 1) return Promise.reject(new Error("模拟响应丢失"));
    return sampleResponse("playlists/import");
  });
  const file = new File([matchingM3U], "重试.m3u");
  const user = userEvent.setup();
  renderApp({ path: pagePath });
  await selectPlaylists(user, file);
  const dialog = within(await screen.findByRole("dialog", { name: "导入歌单" }));
  const retry = await dialog.findByRole("button", { name: "重试" });
  expect(uploads).toHaveLength(1);
  expect(dialog.getByRole("status").textContent).toBe("1 个文件未导入");
  await user.click(retry);
  expect(await dialog.findByRole("img", { name: "《合成导入》的匹配结果：已导入 1 首，共 2 项" })).toBeTruthy();
  expect(dialog.getByRole("status").textContent).toBe("已新建 1 个歌单，共 1 首");
  expect(dialog.queryByRole("button", { name: "重试" })).toBeNull();
  expect(uploads).toHaveLength(2);
  expect(uploads[0]?.file).toBe(file);
  expect(uploads[1]?.file).toBe(file);
  expect(uploads[1]?.path).toBe(uploads[0]?.path);
  const firstKey = uploads[0]?.headers.get("Idempotency-Key");
  expect(firstKey).toEqual(expect.any(String));
  expect(uploads[1]?.headers.get("Idempotency-Key")).toBe(firstKey);
});

it("拖入窗口时显示放下提示，混合文件只上传歌单", async () => {
  setup();
  const uploads = installPlaylistUploads(() => sampleResponse("playlists/import"));
  const file = new File([matchingM3U], "拖入.M3U8");
  const ignored = new File(["说明"], "说明.txt", { type: "audio/x-mpegurl" });
  renderApp({ path: pagePath });
  await screen.findByText("还没有歌单");

  const drop = dragFiles(file, ignored);
  expect(screen.getByText("松开以导入歌单")).toBeTruthy();
  expect(uploads).toHaveLength(0);
  drop();
  expect(screen.queryByText("松开以导入歌单")).toBeNull();
  expect(await screen.findByText("已忽略 1 个不是 M3U 歌单的文件。")).toBeTruthy();
  const dialog = within(await screen.findByRole("dialog", { name: "导入歌单" }));
  expect(await dialog.findByText("已新建 1 个歌单，共 1 首")).toBe(dialog.getByRole("status"));
  expect(uploads).toHaveLength(1);
  expect(uploads[0]?.file).toBe(file);
});

it("只拖入非歌单文件时给出格式提示且不上传", async () => {
  setup();
  const uploads = installPlaylistUploads(() => sampleResponse("playlists/import"));
  renderApp({ path: pagePath });
  await screen.findByText("还没有歌单");

  const drop = dragFiles(new File(["说明"], "说明.txt"), new File([], "曲目.flac"));
  drop();
  expect(await screen.findByText("只能导入 .m3u 或 .m3u8 文件。")).toBeTruthy();
  expect(screen.queryByText("松开以导入歌单")).toBeNull();
  expect(screen.queryByRole("dialog", { name: "导入歌单" })).toBeNull();
  expect(uploads).toHaveLength(0);
});

it("对话框打开时拖入的歌单排在已经等待的文件之后", async () => {
  setup();
  const first = new File([matchingM3U], "第一份.m3u8");
  const second = new File([matchingM3U], "第二份.m3u8");
  const third = new File([matchingM3U], "追加.m3u");
  const response = deferred<Response>();
  const uploads = installPlaylistUploads(({ file }) => {
    if (file === first) return response.promise;
    const serial = file === second ? 2 : 3;
    return jsonResponse(201, { ...importedSample, playlist: { ...importedSample.playlist, id: `00000000-0000-4000-8000-00000000000${serial}`, name: file.name } });
  });
  const user = userEvent.setup();
  renderApp({ path: pagePath });
  await selectPlaylists(user, first, second);
  const dialog = within(await screen.findByRole("dialog", { name: "导入歌单" }));
  expect(dialog.getByRole("status").textContent).toBe("正在导入 1 / 2");

  const drop = dragFiles(third);
  drop();
  expect(dialog.getByText(third.name)).toBeTruthy();
  expect(dialog.getAllByRole("img", { name: "等待导入" })).toHaveLength(2);
  expect(dialog.getByRole("status").textContent).toBe("正在导入 1 / 3");
  expect(uploads.map(({ file }) => file)).toEqual([first]);

  await act(async () => response.resolve(sampleResponse("playlists/import")));
  expect(await dialog.findByText("已新建 3 个歌单，共 3 首")).toBe(dialog.getByRole("status"));
  expect(uploads.map(({ file }) => file)).toEqual([first, second, third]);
});

it("点完成后标记本次新建的歌单卡片", async () => {
  const data = setup();
  const { playlist } = importedSample;
  const track = historyItem(1);
  seedPersonalTracks(data, [track]);
  installPlaylistUploads(() => {
    seedPlaylist(data, owner, { id: playlist.id, name: playlist.name, trackIds: [track.track_id] });
    return sampleResponse("playlists/import");
  });
  const user = userEvent.setup();
  renderApp({ path: pagePath });
  await selectPlaylists(user, new File([matchingM3U], "新歌单.m3u8"));
  const dialog = within(await screen.findByRole("dialog", { name: "导入歌单" }));
  await dialog.findByRole("link", { name: playlist.name });
  await user.click(dialog.getByRole("button", { name: "完成" }));

  expect(screen.queryByRole("dialog", { name: "导入歌单" })).toBeNull();
  const link = await within(screen.getByRole("main")).findByRole("link", { name: /合成导入/ });
  expect(link.closest("li")?.getAttribute("data-fresh")).toBe("true");
});

it("歌单操作菜单下载该歌单的 M3U8 附件", async () => {
  const data = setup();
  const id = "00000000-0000-4000-8000-000000000022";
  seedPlaylist(data, owner, { id, name: "导出歌单" });
  const user = userEvent.setup();
  renderApp({ path: `${pagePath}/${id}` });
  await screen.findByRole("heading", { name: "导出歌单" });
  await user.click(screen.getByRole("button", { name: "歌单操作" }));
  const downloads: { href: string | null; download: string | null }[] = [];
  const click = vi.spyOn(HTMLAnchorElement.prototype, "click").mockImplementation(function (this: HTMLAnchorElement) {
    downloads.push({ href: this.getAttribute("href"), download: this.getAttribute("download") });
  });
  try {
    await user.click(screen.getByRole("menuitem", { name: "导出为 M3U8" }));
    expect(downloads).toEqual([{ href: `${playlistsPath}/${id}/export`, download: "" }]);
  } finally {
    click.mockRestore();
  }
});
