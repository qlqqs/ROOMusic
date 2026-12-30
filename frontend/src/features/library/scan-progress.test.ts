import { describe, expect, it } from "vitest";
import { sampleBody } from "../../test/api-samples";
import { decodeScan, type ScanDTO, type ScanProgressDTO } from "./api/decoders";
import { progressCurrentFolderText, progressFilesText, progressPercent, progressStageText, progressValueText } from "./scan-progress";

const scanSample = (name: string) => decodeScan(sampleBody(`scan-feedback/${name}`));
function withProgress(scan: ScanDTO, patch: Partial<ScanProgressDTO>): ScanDTO {
  if (scan.progress === undefined || scan.progress === null) throw new Error("样本缺少进度");
  return { ...scan, progress: { ...scan.progress, ...patch } };
}

// 可见文字与读屏语义（进度条、播报）见 app/scan-feedback.test.tsx 与 shared/ui/meter.test.tsx。
describe("扫描进度的数值与文字", () => {
  it("保留服务端进度精度，进度条的文字包含目录、阶段和全局文件累计", () => {
    const scan = scanSample("second-root-reading");
    expect(progressPercent(scan)).toBe(49.65);
    expect(progressValueText(scan)).toBe("第 2 / 共 2 个目录，读取标签，已处理 250 / 400 个文件，整体进度 49.6500%");
  });

  it("数文件的完成数使用目录单位，不拿已发现文件冒充处理进度", () => {
    const scan = withProgress(scanSample("counting-admin"), { completed: 1, files_counted: 1234 });
    expect(progressFilesText(scan)).toBe("已统计 1,234 个文件");
    expect(progressValueText(scan)).toBe("正在统计文件，已检查 1 / 2 个目录，已统计 1,234 个文件，整体进度 0.0000%");
  });

  it("全部目录结束后的 saving 不捏造当前目录，显示保存扫描结果", () => {
    const saving = withProgress(scanSample("saving-admin"), { percent_ppm: 990_000, completed: 2 });
    const scan = { ...saving, root_progress: { index: null, total: 2, id: null, name: null } };
    expect(progressCurrentFolderText(scan)).toBeNull();
    expect(progressValueText(scan)).toBe("保存扫描结果，已处理 100 / 400 个文件，整体进度 99.0000%");
  });

  it("计数后增添文件 A>T 时保留原总数，改用计数时文案而非超额比例", () => {
    const scan = withProgress(scanSample("reading_tags-admin"), { files_processed: 1235, files_total: 1200, files_changed: true, percent_ppm: 998_000 });
    expect(progressFilesText(scan)).toBe("已处理 1,235 个文件（统计时为 1,200 个）");
    expect(progressPercent(scan)).toBe(99);
  });

  it("处理阶段总数未知时只展示已处理文件，不编造分母", () => {
    expect(progressFilesText(withProgress(scanSample("reading_tags-admin"), { files_total: null, count_complete: false }))).toBe("已处理 50 个文件");
  });

  it("没有进度数据的旧扫描不给数值，运行中写正在准备", () => {
    const scan: ScanDTO = { ...scanSample("legacy"), status: "running", finished_at: null };
    expect(progressPercent(scan)).toBeNull();
    expect(progressStageText(scan)).toBeNull();
    expect(progressValueText(scan)).toBe("正在准备");
  });

  it("阶段文字只说目录序号与阶段；同阶段只增加文件数时不变，换目录即使仍读取标签也变", () => {
    const scan = scanSample("reading_tags-admin");
    expect(progressStageText(scan)).toBe("第 1 / 共 2 个目录，读取标签");
    expect(progressStageText(withProgress(scan, { completed: 75, files_processed: 75, percent_ppm: 170_000 }))).toBe("第 1 / 共 2 个目录，读取标签");
    expect(progressStageText(scanSample("second-root-started"))).toBe("第 2 / 共 2 个目录，读取标签");
  });

  it("按权威快照跨根 saving→reading_tags 单调展示，不因局部分子重置倒退", () => {
    const names = ["counting-admin", "reading_tags-admin", "organizing-admin", "saving-admin", "first-root-saved", "second-root-started", "second-root-reading", "terminal-succeeded"];
    expect(names.map((name) => progressPercent(scanSample(name)))).toEqual([0, 12.05, 19.1, 23.8, 28.5, 28.5, 49.65, 100]);
  });

  it.each(["succeeded", "failed", "canceled", "incomplete"] as const)("%s 终态停在服务端快照，没成功的写停止的位置", (status) => {
    const scan = scanSample(`terminal-${status}`);
    expect(progressPercent(scan)).toBe(status === "succeeded" ? 100 : 49.65);
    if (status === "succeeded") expect(progressStageText(scan)).toBeNull();
    else expect(progressValueText(scan)).toContain("停止于第 2 / 共 2 个目录，读取标签");
  });

  it.each(["running", "failed", "canceled", "incomplete"] as const)("%s 即使快照达到 100%也最多显示 99%%", (status) => {
    expect(progressPercent({ ...withProgress(scanSample("reading_tags-admin"), { percent_ppm: 1_000_000 }), status })).toBe(99);
  });

  it("请求取消仍显示最新进度，不把意图当终态", () => {
    const scan = { ...scanSample("reading_tags-admin"), cancel_requested_at: "2026-01-01T00:00:02Z" };
    expect(progressPercent(scan)).toBe(12.05);
    expect(progressValueText(scan)).not.toContain("停止于");
  });
});
