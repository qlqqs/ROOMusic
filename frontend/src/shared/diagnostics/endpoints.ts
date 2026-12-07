// 诊断自己用的两个接口：记录上传与现场检查结果回传。它们本身不进记录（network.ts 跳过）。

export const CLIENT_EVENTS_PATH = "/api/v1/diagnostics/client-events";
const PROBE_RESULT_PREFIX = "/api/v1/diagnostics/probes/";

export function probeResultPath(probeId: string): string {
  return `${PROBE_RESULT_PREFIX}${probeId}/result`;
}

export function isDiagnosticsUpload(path: string): boolean {
  return path === CLIENT_EVENTS_PATH || path.startsWith(PROBE_RESULT_PREFIX);
}
