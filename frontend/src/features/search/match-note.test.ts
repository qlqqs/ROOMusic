import { describe, expect, it } from "vitest";
import type { MatchField, MatchRole, SearchMatchDTO } from "./api/decoders";
import { matchNote } from "./match-note";

function match(overrides: Partial<SearchMatchDTO> = {}): SearchMatchDTO {
  return { kind: "contains", field: "credit", role: "composer", original: "久石譲", artist_id: null, alias: null, release_id: null, track_id: null, ...overrides };
}

describe("匹配说明", () => {
  it.each<{ role: MatchRole; label: string }>([
    { role: "composer", label: "作曲" }, { role: "conductor", label: "指挥" },
    { role: "performer", label: "演奏" }, { role: "producer", label: "制作人" },
    { role: "other", label: "署名" },
  ])("$role 显示角色与原文，不自行规范化", ({ role, label }) => {
    expect(matchNote(match({ role }), ["Summer"])).toBe(`${label}：久石譲`);
  });

  it.each<{ field: MatchField; original: string; label: string }>([
    { field: "label", original: "音樂廠牌", label: "厂牌" },
    { field: "catalog_number", original: "ＳＲＣＬ-1234", label: "编号" },
    { field: "release_title", original: "ＡＢＣ 愛", label: "专辑" },
    { field: "work_title", original: "幻想交響曲", label: "作品" },
    { field: "work_catalog", original: "Ｈ 48", label: "作品编号" },
  ])("$field 保留实际命中的原文", ({ field, original, label }) => {
    expect(matchNote(match({ field, original, role: null }), [])).toBe(`${label}：${original}`);
  });

  it.each<MatchField>(["release_title", "track_title", "credit", "label", "catalog_number", "work_title", "work_catalog"])(
    "%s 已显示原文时不再重复", (field) => {
      expect(matchNote(match({ field }), ["Summer", "久石譲", "电影原声"])).toBeNull();
    },
  );

  it("另一个版本的标题命中仍说明原文，不因字段是标题就丢掉", () => {
    expect(matchNote(match({ field: "release_title", original: "ＡＢＣ 愛", role: null }), ["原版专辑", "原版艺人"])).toBe("专辑：ＡＢＣ 愛");
  });

  it.each(["", " \t\n "])("没有可显示原文时不生成空说明（%j）", (original) => {
    expect(matchNote(match({ original }), [])).toBeNull();
  });

  it.each<MatchField>(["release_artist", "album_artist", "track_artist", "artist_name", "artist_alias"])(
    "%s 即使原文不同于结果显示的艺人名也省略说明", (field) => {
      expect(matchNote(match({ field, role: null, original: "Teresa Teng", alias: "Teresa Teng" }), ["邓丽君"])).toBeNull();
    },
  );

  it("不认识的命中字段不写说明", () => {
    expect(matchNote(match({ field: "other", role: null }), [])).toBeNull();
  });

  it.each<MatchRole>(["release_artist", "album_artist", "track_artist"])("艺人署名 %s 不写命中说明", (role) => {
    expect(matchNote(match({ field: "credit", role, original: "Teresa Teng" }), [])).toBeNull();
  });
});
