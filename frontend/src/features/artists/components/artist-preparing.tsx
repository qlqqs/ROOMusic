import { useMessages } from "../../../shared/i18n";
import { artistMessages } from "../messages";
/** 艺人数据还在整理：只说一句。目录状态变成就绪后，查询键随 epoch 变化，页面自动重新读取。 */
export function ArtistPreparing() {
  const m = useMessages(artistMessages);
  return <p role="status">{m.preparing}</p>;
}
