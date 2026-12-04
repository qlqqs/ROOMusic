import { Library } from "lucide-react";
import { EmptyState } from "../../../shared/ui";
import { useCatalogStats } from "../hooks/use-catalog-stats";
import { useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

/**
 * 概览主栏的空曲库说明（成员）：资料库里还没有专辑时出现，其余时候不渲染（统计还没读到时也不渲染，不闪一下）。
 * 管理员不用它：添加目录是概览“开始使用”清单的第一步，由 app 组合。
 */
export function LibraryEmptyState() {
  const m = useMessages(catalogMessages);
  const stats = useCatalogStats();
  if (stats.data === undefined || stats.data.albums > 0) return null;
  return (
    <EmptyState icon={<Library size={22} />} title={m.libraryEmpty}>
      {m.libraryEmptyHint}
    </EmptyState>
  );
}
