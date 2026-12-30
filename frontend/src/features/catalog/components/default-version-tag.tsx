import { Bookmark } from "lucide-react";
import { StatusTag } from "../../../shared/ui";
import { useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

/**
 * 这个发行是这张专辑生效中的默认发行（管理员指定的）：专辑卡片、打开专辑与发行标签都以它为先。
 * 用在对比对话框的列头（发行标签与窄屏的对比只放书签图标）；文字加图标，不只靠颜色；自动选择时没有任何发行带这个标签。
 */
export function DefaultVersionTag() {
  const m = useMessages(catalogMessages);
  return (
    <StatusTag tone="outline" icon={<Bookmark size={12} />}>
      {m.defaultRelease}
    </StatusTag>
  );
}
