import { AudioWaveform, Infinity as InfinityIcon } from "lucide-react";
import type { SimilarStart } from "../../features/catalog";
import { useSonicAvailable } from "../../features/library";
import { usePlayerSelector, usePlayerEngine } from "../../features/player";
import { Button, type MenuAction } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { useSimilarPlayback } from "./similar-playback";
import { routeMessages } from "./messages";

const icon = <AudioWaveform size={16} />;

/** 只有图标的“播放相似曲目”（播放器的当前曲目、艺人页头部）：相似功能不可用时不出现。 */
export function SimilarButton({ start }: { start: SimilarStart }) {
  const m = useMessages(routeMessages);
  const similar = useSimilarPlayback();
  if (!similar.available) return null;
  return <Button variant="icon" icon={icon} label={m.playSimilar} busy={similar.pending !== null} onClick={() => similar.start(start)} />;
}

/** “更多操作”里的“播放相似曲目”（专辑页头部）：不可用时是空列表，菜单里不留这一项。 */
export function useSimilarMenuActions(start: SimilarStart): readonly MenuAction[] {
  const m = useMessages(routeMessages);
  const similar = useSimilarPlayback();
  if (!similar.available) return [];
  return [{ id: "similar", label: m.playSimilar, icon, disabled: similar.pending !== null, onSelect: () => similar.start(start) }];
}

/**
 * 队列头部的自动续播开关（按播放区保存）：开着时，顺序播放放到最后一首，服务端在后面接上相似曲目。
 * 图标按钮按下即开；相似功能不可用时不出现。
 */
export function AutoplayToggle() {
  const m = useMessages(routeMessages);
  const available = useSonicAvailable();
  const engine = usePlayerEngine();
  const autoplay = usePlayerSelector((snapshot) => snapshot.settings.autoplay);
  if (!available) return null;
  return (
    <Button
      variant="icon"
      icon={<InfinityIcon size={16} />}
      label={m.autoplay}
      tooltip={autoplay ? m.autoplayOnHint : m.autoplayOffHint}
      aria-pressed={autoplay}
      onClick={() => engine.setPlaybackSettings({ autoplay: !autoplay })}
    />
  );
}
