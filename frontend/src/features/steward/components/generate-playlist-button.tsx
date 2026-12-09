import { useNavigate } from "@tanstack/react-router";
import { Sparkles } from "lucide-react";
import { useMediaQuery } from "../../../shared/lib/use-media-query";
import { Button } from "../../../shared/ui";
import { saveDraft, setDockOpen, startBlankConversation } from "../dock-store";
import { useStewardEntry } from "../hooks/use-steward-settings";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 歌单列表头部的“用 AI 生成歌单”：与“交给管家”同一套打开方式（新对话、输入框预填一句开头，不自动发出；窄屏转到管家整页）。
 * 还没配置模型时照样显示，打开后是管家现有的设置引导；管家被管理员关闭时不显示。
 */
export function StewardPlaylistButton() {
  const m = useMessages(stewardMessages);
  const { available } = useStewardEntry();
  const narrow = useMediaQuery("(max-width: 767px)");
  const navigate = useNavigate();
  if (!available) return null;
  return (
    <Button
      variant="icon"
      icon={<Sparkles size={18} />}
      label={m.generatePlaylist}
      data-steward-handoff=""
      onClick={() => {
        startBlankConversation("playlist");
        saveDraft("new", m.generatePlaylistPrompt);
        if (narrow) void navigate({ to: "/steward" });
        else setDockOpen(true, { focus: true });
      }}
    />
  );
}
