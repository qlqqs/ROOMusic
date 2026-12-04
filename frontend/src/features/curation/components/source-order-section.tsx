import { ArrowDownUp, BookUser, ChevronDown, ChevronUp, FileText, Image, Info, ScanSearch, UserRound, type LucideIcon } from "lucide-react";
import { Button, EmptyState, QueryContent, SettingsGroup, Skeleton, useMutationToast, useTooltip, VisuallyHidden } from "../../../shared/ui";
import type { SourceOrderCapability, SourceOrderDTO } from "../api/source-order";
import { useSetSourceOrder, useSourceOrders } from "../hooks/use-source-order";
import styles from "./source-order-section.module.css";

const capabilityMeta: Record<SourceOrderCapability, { label: string; icon: LucideIcon }> = {
  identification: { label: "识别", icon: ScanSearch },
  cover_art: { label: "封面", icon: Image },
  lyrics: { label: "歌词", icon: FileText },
  artist_image: { label: "艺人图片", icon: UserRound },
  artist_bio: { label: "艺人简介", icon: BookUser },
};

function sourceLabel(source: SourceOrderDTO["sources"][number]): string {
  return source.id.startsWith("plugin:") ? `${source.name}（插件）` : source.name;
}

/** 识别一列的先后管显示：多个来源给了同一字段时取靠前的；插件总在 MusicBrainz 有结论后再查。 */
function DisplayOrderHint() {
  const text = "多个来源提供同一字段时，按此顺序显示";
  const tip = useTooltip(text);
  return (
    <span className={styles.hint} tabIndex={0} {...tip.triggerProps}>
      <Info size={13} aria-hidden="true" />
      <VisuallyHidden>{text}</VisuallyHidden>
      {tip.tooltip}
    </span>
  );
}

function OrderList({ item, onMove }: { item: SourceOrderDTO; onMove: (from: number, to: number) => void }) {
  const { label, icon: Icon } = capabilityMeta[item.capability];
  return (
    <div className={styles.cell}>
      <h3 className={styles.capability}>
        <Icon size={15} aria-hidden="true" />
        {label}
        {item.capability === "identification" ? <DisplayOrderHint /> : null}
      </h3>
      <ol className={styles.list} aria-label={`${label}的来源顺序`}>
        {item.sources.map((source, index) => {
          const name = sourceLabel(source);
          return (
            <li key={source.id} className={styles.row}>
              <span className={styles.rank} aria-hidden="true">
                {index + 1}
              </span>
              <span className={styles.name}>{name}</span>
              <span className={styles.moves}>
                <Button variant="icon" icon={<ChevronUp size={16} />} label={`上移 ${name}`} disabled={index === 0} onClick={() => onMove(index, index - 1)} />
                <Button variant="icon" icon={<ChevronDown size={16} />} label={`下移 ${name}`} disabled={index === item.sources.length - 1} onClick={() => onMove(index, index + 1)} />
              </span>
            </li>
          );
        })}
      </ol>
    </div>
  );
}

/**
 * “来源先后”：封面、歌词、艺人图文按列出的先后依次询问，前一个有结果就不再问后面的；识别里插件之间同样依次询问，
 * 插件总在 MusicBrainz 有结论后再查，MusicBrainz 的位置只决定多个来源给了同一字段时谁的值显示在前。
 * 只列出有两个以上来源的能力。移动即提交，成功不打扰；失败或被别人先改过时弹出提示，并回到服务器上的先后。
 */
export function SourceOrderSection() {
  const orders = useSourceOrders();
  const setOrder = useSetSourceOrder();
  useMutationToast(setOrder, {
    failure: { title: "无法更改来源顺序", messages: { order_conflict: "来源顺序已被修改，已更新为最新顺序，请重新调整。" } },
    key: "source-order",
  });
  return (
    <SettingsGroup title="来源顺序">
      <QueryContent query={orders} loading={<Skeleton label="正在加载来源顺序…" lines={3} />}>
        {(items) => {
          const adjustable = items.filter((item) => item.sources.length > 1);
          if (adjustable.length === 0) {
            return (
              <EmptyState compact icon={<ArrowDownUp />} title="每类信息目前只有一个来源">
                安装更多数据来源插件后，可以在这里调整先后。
              </EmptyState>
            );
          }
          return (
            <div className={styles.grid} data-settings-flush="">
              {adjustable.map((item) => (
                <OrderList
                  key={item.capability}
                  item={item}
                  onMove={(from, to) => {
                    const ids = item.sources.map((source) => source.id);
                    const [moved] = ids.splice(from, 1);
                    if (moved === undefined) return;
                    ids.splice(to, 0, moved);
                    setOrder.mutate({ capability: item.capability, sources: ids });
                  }}
                />
              ))}
            </div>
          );
        }}
      </QueryContent>
    </SettingsGroup>
  );
}
