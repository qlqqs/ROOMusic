import { useNavigate } from "@tanstack/react-router";
import { Sparkles } from "lucide-react";
import { useMediaQuery } from "../../../shared/lib/use-media-query";
import { Button } from "../../../shared/ui";
import { saveDraft, setDockOpen, startBlankConversation, type NewConversationTopic } from "../dock-store";
import { useStewardEntry } from "../hooks/use-steward-settings";
import { useMessages } from "../../../shared/i18n";
import { stewardMessages } from "../messages";

/**
 * 管理列表头部的“交给管家”：打开面板、开一个新对话，把一句处理这个列表的提示填进输入框，焦点在末尾，由用户补充后自己发；不自动发出。
 * 提示只说哪个页面的哪个列表（带当前筛选），具体的项由管家自己用工具查。
 * 窄屏（小于 768px）没有停靠面板：转到管家整页的新对话，提示同样在输入框里。
 * 管家不可用（被管理员关闭、还没配置）时不显示；列表为空或还没读到数目时停用，悬停说明原因。
 * data-steward-handoff 让外壳认出焦点来自这里，面板就绪后把焦点移进输入框。
 */
export function StewardHandoffButton({ prompt, count }: { prompt: string; count: number | undefined }) {
  const m = useMessages(stewardMessages);
  const { available, configured, name } = useStewardEntry();
  const handoff = useStewardHandoff();
  if (!available || !configured) return null;
  const tooltip =
    count === undefined ? m.loadingList : count === 0 ? m.listEmpty : m.handoffTip(name);
  return (
    <Button
      icon={<Sparkles size={14} aria-hidden="true" />}
      disabled={count === undefined || count === 0}
      tooltip={tooltip}
      data-steward-handoff=""
      onClick={() => handoff(prompt)}
    >
      {m.handoff(name)}
    </Button>
  );
}

/**
 * 交给管家的动作：开一个空白新对话，把提示填进输入框，由用户补充后自己发送。
 * 宽屏打开面板并把焦点移进输入框；窄屏（小于 768px）没有面板，转到管家整页。触发它的元素要带 data-steward-handoff。
 * topic 标明新对话的用途，空白对话据此给出对应的建议。
 */
export function useStewardHandoff(): (prompt: string, topic?: NewConversationTopic) => void {
  const narrow = useMediaQuery("(max-width: 767px)");
  const navigate = useNavigate();
  return (prompt, topic) => {
    startBlankConversation(topic);
    saveDraft("new", prompt);
    if (narrow) void navigate({ to: "/steward" });
    else setDockOpen(true, { focus: true });
  };
}
