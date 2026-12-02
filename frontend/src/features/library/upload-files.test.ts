import { describe, expect, it } from "vitest";
import { groupBytes, groupFiles, groupTrackCount, pickedFromInput, type PickedFile } from "./upload-files";

const file = (name: string, size = 10) => new File([new Uint8Array(size)], name);
const pick = (relativePath: string, size = 10): PickedFile => ({ file: file(relativePath.split("/").pop() ?? relativePath, size), relativePath });

describe("groupFiles", () => {
  it("按顶层文件夹分组，保留子文件夹，零散文件合成一组、路径只有文件名", () => {
    const { groups, skipped } = groupFiles(
      [],
      [pick("Kind of Blue/CD1/01 So What.flac", 100), pick("Kind of Blue/CD2/01 Flamenco.flac", 50), pick("Kind of Blue/cover.jpg", 5), pick("a.mp3", 7), pick("b.m4a", 3)],
    );
    expect(skipped).toEqual([]);
    expect(groups.map((group) => [group.name, group.files.map((entry) => entry.path)])).toEqual([
      ["Kind of Blue", ["Kind of Blue/CD1/01 So What.flac", "Kind of Blue/CD2/01 Flamenco.flac", "Kind of Blue/cover.jpg"]],
      [null, ["a.mp3", "b.m4a"]],
    ]);
    const [album, loose] = groups;
    expect(album && groupTrackCount(album)).toBe(2);
    expect(album && groupBytes(album)).toBe(155);
    expect(loose && groupTrackCount(loose)).toBe(2);
  });

  it("略过不支持的扩展名、点开头的文件与忽略的文件夹", () => {
    const { groups, skipped } = groupFiles(
      [],
      [pick("Album/desktop.ini"), pick("Album/.DS_Store"), pick("Album/@eaDir/01.flac"), pick("Album/__MACOSX/01.flac"), pick("Album/.hidden/01.flac"), pick("Album/01.flac"), pick("Album/rip.log"), pick("Album/booklet.pdf"), pick("Album/01.lrc"), pick("Album/album.cue")],
    );
    expect(skipped).toEqual(["Album/desktop.ini", "Album/.DS_Store", "Album/@eaDir/01.flac", "Album/__MACOSX/01.flac", "Album/.hidden/01.flac"]);
    expect(groups[0]?.files.map((entry) => entry.path)).toEqual(["Album/01.flac", "Album/rip.log", "Album/booklet.pdf", "Album/01.lrc", "Album/album.cue"]);
    expect(groups[0] && groupTrackCount(groups[0])).toBe(1);
  });

  it("继续添加时合并同名分组，同一路径以新选的为准", () => {
    const first = groupFiles([], [pick("Album/01.flac", 1), pick("x.flac", 1)]);
    const second = groupFiles(first.groups, [pick("Album/01.flac", 9), pick("Album/02.flac", 2), pick("y.flac", 1), pick("x.flac", 4)]);
    expect(second.groups.map((group) => [group.name, group.files.map((entry) => [entry.path, entry.file.size])])).toEqual([
      ["Album", [["Album/01.flac", 9], ["Album/02.flac", 2]]],
      [null, [["x.flac", 4], ["y.flac", 1]]],
    ]);
    // 原分组不被改动。
    expect(first.groups[0]?.files).toHaveLength(1);
  });

  it("扩展名不区分大小写", () => {
    expect(groupFiles([], [pick("A/01.FLAC"), pick("A/Cover.JPG")]).groups[0]?.files).toHaveLength(2);
  });
});

describe("pickedFromInput", () => {
  it("选文件夹时用 webkitRelativePath，选文件时用文件名", () => {
    const inFolder = file("01.flac");
    Object.defineProperty(inFolder, "webkitRelativePath", { value: "Album/01.flac" });
    expect(pickedFromInput([inFolder, file("a.mp3")]).map((item) => item.relativePath)).toEqual(["Album/01.flac", "a.mp3"]);
  });
});
