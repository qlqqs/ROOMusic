import { decodeTagRun } from "../features/tagwriteback/api/decoders";
import { sampleBody } from "./api-samples";

export const tagWritebackPath = "/api/v1/admin/tag-writeback";
export const tagRunsPath = `${tagWritebackPath}/runs`;
export const tagLatestPath = `${tagRunsPath}/latest`;
export const tagSummaryPath = `${tagWritebackPath}/summary`;

/** 从后端响应样本取运行数据，供用例安排轮询结果。 */
export function tagRunSample(name: "start" | "waiting" | "restore" | "cancel") {
  return decodeTagRun(sampleBody(`tag-writeback/${name}`)).run;
}
