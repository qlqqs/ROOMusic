import { render, screen, within } from "@testing-library/react";
import userEvent from "@testing-library/user-event";
import { expect, it, vi } from "vitest";
import { sampleBody } from "../../../test/api-samples";
import { decodeReleaseDetail, type FieldProvenanceDTO } from "../api/decoders";
import { EvidenceSection } from "./evidence-section";

const release = decodeReleaseDetail(sampleBody("releases/match-names"));
const open = () => userEvent.click(screen.getByText("取值来历"));

it("对照列头只写一次，当前值有读屏标记，补上的字段与一致项单独汇总", async () => {
  const extraFields: FieldProvenanceDTO[] = [
    { field: "album_types", layer: "external", source: "musicbrainz", value: ["Album"], overridden: [{ layer: "scan", value: "?", valid: false, reason: "placeholder" }] },
    { field: "isrc", track_id: "00000000-0000-4000-8000-000000000003", layer: "external", source: "musicbrainz", value: "XX0000000001", overridden: [] },
  ];
  const title = release.provenance.find(({ field, track_id }) => field === "title" && track_id === undefined);
  const track = release.provenance.find(({ field, track_id }) => field === "title" && track_id !== undefined);
  const artist = release.provenance.find(({ field }) => field === "album_artist");
  if (title === undefined || track === undefined || artist === undefined) throw new Error("缺少后端写法样本");
  const renderAdopt = vi.fn();
  render(<EvidenceSection release={{ ...release, provenance: [title, track, artist, ...extraFields] }} isAdmin={false} renderAdopt={renderAdopt} />);
  await open();

  expect(screen.getAllByText("本地", { exact: true })).toHaveLength(1);
  expect(screen.getAllByText("MusicBrainz", { exact: true })).toHaveLength(1);
  const list = within(screen.getByRole("list", { name: "与外部信息不同的字段" }));
  const rows = list.getAllByRole("listitem");
  expect(rows).toHaveLength(2);
  expect(rows.map((row) => row.querySelector("[data-shown]")?.textContent)).toEqual([
    expect.stringContaining("Album（页面显示此值）"),
    expect.stringContaining("Album A track 1（页面显示此值）"),
  ]);
  expect(list.getAllByText("（页面显示此值）")).toHaveLength(2);
  expect(list.queryByRole("button", { name: /采用|出处/ })).toBeNull();
  expect(renderAdopt).not.toHaveBeenCalled();
  const chips = within(screen.getByRole("list", { name: "MusicBrainz补全" }));
  expect(chips.getByLabelText("专辑艺人：Artist A，来自MusicBrainz")).toBeTruthy();
  expect(chips.getByLabelText("ISRC：1 首，来自MusicBrainz")).toBeTruthy();
  expect(screen.getByText("1 项一致")).toBeTruthy();
});

it("没有 provenance 时在展开后说明这个版本没有记录取值", async () => {
  render(<EvidenceSection release={{ ...release, provenance: [] }} isAdmin={false} />);
  await open();
  expect(screen.getByText("此发行没有记录取值。")).toBeTruthy();
  expect(screen.queryByRole("list")).toBeNull();
});

it("一致项默认收起，展开后列出字段与一致的曲目数", async () => {
  const provenance: FieldProvenanceDTO[] = [
    { field: "album_artist", layer: "scan", value: "Quartet", overridden: [{ layer: "external", source: "musicbrainz", value: "Quartet", valid: true }] },
    ...["track-1", "track-2"].map((track_id): FieldProvenanceDTO => ({ field: "duration_ms", track_id, layer: "scan", value: 180_000, overridden: [] })),
  ];
  render(<EvidenceSection release={{ ...release, provenance }} isAdmin={false} />);
  await open();

  const summary = screen.getByText("3 项一致", { selector: "summary" });
  const details = summary.closest("details");
  if (details === null) throw new Error("缺少一致项的折叠区域");
  expect(details.open).toBe(false);
  await userEvent.click(summary);
  expect(details.open).toBe(true);
  const list = within(screen.getByRole("list", { name: "各来源一致的字段" }));
  const [albumField, trackField] = list.getAllByRole("listitem");
  expect(albumField?.textContent).toBe("专辑艺人");
  expect(trackField?.textContent).toBe("时长2 首");
});
