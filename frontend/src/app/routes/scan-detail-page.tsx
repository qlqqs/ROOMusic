import { ScanDetail } from "../../features/library";

/**
 * 扫描详情页的按需加载入口。
 * 路由直接 import(library 公开入口) 会取到整个模块命名空间，打包器无法丢掉未用的导出，
 * 外壳又静态导入同一入口，整个 library 管理组件因此进首屏。经本文件按名导入就没有这个问题。
 */
export function ScanDetailPage({ scanId }: { scanId: string }) {
  return <ScanDetail scanId={scanId} />;
}
