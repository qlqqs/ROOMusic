import { useMemo } from "react";
import type { ReleaseDescriptionDTO } from "../api/decoders";
import { type MediaTextAdmin, MediaTextBlock, type MediaTextLabels } from "../../../shared/ui/media-text";
import { useMessages } from "../../../shared/i18n";
import { catalogMessages } from "../messages";

/** 管理员对这个版本介绍的写入，由页面给出（catalog 不发写请求）。 */
export type AlbumDescriptionControls = MediaTextAdmin;

/**
 * 专辑页版本切换下方的介绍，只属于正在看的这个版本（写法见 MediaTextBlock，与艺人简介相同）。
 * 没有介绍、也不是管理员时什么都不渲染；管理员另有“添加介绍”“编辑介绍”“介绍有误”。
 * 正文铺满曲目那一栏，和曲目表同宽。
 */
export function AlbumDescription({ description, controls }: { description: ReleaseDescriptionDTO | null; controls: AlbumDescriptionControls | null }) {
  const m = useMessages(catalogMessages);
  const labels = useMemo<MediaTextLabels>(
    () => ({
      region: m.albumDescription,
      editRegion: m.editDescription,
      field: m.description,
      sourceDialog: m.descriptionSource,
      sourceSummary: m.descriptionSourceSummary,
      add: m.addDescription,
      edit: m.editDescriptionShort,
      wrong: m.descriptionWrong,
      expand: m.expandDescription,
      collapse: m.collapseDescription,
      save: m.saveDescription,
      saving: m.savingDescription,
      cancel: m.cancelEdit,
    }),
    [m],
  );
  return <MediaTextBlock media={description} admin={controls} labels={labels} wide />;
}
