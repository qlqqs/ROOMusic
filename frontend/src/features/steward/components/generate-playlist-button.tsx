import { Sparkles } from "lucide-react";
import { Button } from "../../../shared/ui";
import { useStewardEntry } from "../hooks/use-steward-settings";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";
import { useStewardHandoff } from "./handoff-button";

/**
 * 歌单列表头部的“用 AI 生成歌单”：与“交给管家”同一套打开方式（新对话、输入框预填一句开头，不自动发出；窄屏转到管家整页）。
 * 还没配置模型时照样显示，打开后是管家现有的设置引导；管家被管理员关闭时不显示。
 */
export function StewardPlaylistButton() {
  const m = useMessages(stewardMessages);
  const { available } = useStewardEntry();
  const handoff = useStewardHandoff();
  if (!available) return null;
  return (
    <Button
      variant="icon"
      icon={<Sparkles size={18} />}
      label={m.generatePlaylist}
      data-steward-handoff=""
      onClick={() => handoff(m.generatePlaylistPrompt, "playlist")}
    />
  );
}
