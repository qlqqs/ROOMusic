// 页面诊断：浏览器端的请求、错误、加载、操作轨迹与环境记录（上传入库，管家用 query_database 查），
// 以及管家经事件流下发的现场只读检查。只在 main.tsx 装一次；测试里不装，各导出函数在未安装时什么都不做。

import { installActions } from "./actions";
import { instrumentConsole } from "./console";
import { isDiagnosticsUpload } from "./endpoints";
import { currentFrontendBuild, environmentSnapshot, setBackendFrontend, watchEnvironment } from "./environment";
import { installErrors } from "./errors";
import { instrumentMedia, observeResources } from "./media";
import { installNetwork } from "./network";
import { setProbeTransport } from "./probe";
import { record, startRecorder, stopRecorder } from "./recorder";

export { recordRenderError } from "./errors";
export { recordInvalidResponse } from "./network";
export { handleProbeCommand, registerProbeSource } from "./probe";
export { currentPageId, setRecorderAuthenticated as setDiagnosticsAuthenticated } from "./recorder";
export { PRIVATE_PROPS, redactJson } from "./redact";

export function installDiagnostics(): () => void {
  const build = currentFrontendBuild();
  const network = installNetwork({
    onFrontendHeader: (value) => {
      if (setBackendFrontend(value)) record("environment", { change: "backend_frontend_build", frontend_build: build, backend_frontend_build: value, build_match: value === build });
    },
    skip: isDiagnosticsUpload,
  });
  startRecorder({ build, fetch: network.originalFetch, environment: () => environmentSnapshot(build) });
  setProbeTransport(network.originalFetch);
  const cleanups = [installErrors(), installActions(), instrumentConsole(), instrumentMedia(), observeResources(), watchEnvironment(build)];
  return () => {
    for (const cleanup of cleanups) cleanup();
    stopRecorder();
    network.uninstall();
  };
}
