import { describe, expect, it } from "vitest";
import { issueCountsText } from "./issue-text";

describe("issueCountsText", () => {
  it("只写有的类别，字段与缺失曲目带数目，归组冲突每个版本至多一个", () => {
    const counts = (fields: number, grouping: number, missing: number) => ({ fields, uncertain: fields, model_rejected: 0, model_unverified: 0, grouping, missing_tracks: missing, unidentified: 0, correction_shelved: 0 });
    expect(issueCountsText(counts(2, 1, 3))).toBe("2 个字段 · 归组冲突 · 3 首缺失曲目");
    expect(issueCountsText(counts(0, 1, 0))).toBe("归组冲突");
    expect(issueCountsText(counts(1, 0, 0))).toBe("1 个字段");
    expect(issueCountsText(counts(0, 0, 0))).toBe("");
    expect(issueCountsText({ ...counts(0, 0, 0), unidentified: 1, correction_shelved: 1 })).toBe("识别不了 · 修正搁置");
  });
});
