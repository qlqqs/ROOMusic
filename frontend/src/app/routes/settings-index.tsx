import { Navigate } from "@tanstack/react-router";
import { useViewerScope } from "../../features/auth";
import { useCatalogStats } from "../../features/catalog";

/**
 * 设置的入口（/settings）：管理员在资料库还没有专辑时进“曲库”，先把音乐目录加上；其余情况（有专辑、成员、统计读取失败）进“账号”。
 * 统计读到之前什么都不显示，不先闪一下账号页。
 */
export function SettingsIndex() {
  const { viewer } = useViewerScope();
  const isAdmin = viewer.role === "admin";
  const stats = useCatalogStats();
  if (isAdmin && stats.isPending) return null;
  const empty = isAdmin && stats.data !== undefined && stats.data.albums === 0;
  return <Navigate to={empty ? "/settings/library" : "/settings/account"} replace />;
}
