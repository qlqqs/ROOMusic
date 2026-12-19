import { useMemo } from "react";
import type { ArtistBioDTO } from "../api/decoders";
import type { ArtistMediaControls } from "../hooks/use-artist-media";
import { type MediaTextAdmin, MediaTextBlock, type MediaTextLabels, ModelFillAction } from "../../../shared/ui/media-text";
import { useMessages } from "../../../shared/i18n";
import { artistMessages } from "../messages";

/**
 * 艺人页头下方的简介（写法见 MediaTextBlock）：正文最多 3 行折叠，下面一行只有图标——来源、展开；
 * 管理员悬停或聚焦时再浮出“编辑”“简介有误”，没有简介时是“添加简介”，可以补时还有“模型补全”。
 */
export function ArtistBio({ bio, media }: { bio: ArtistBioDTO | null; media: ArtistMediaControls | null }) {
  const m = useMessages(artistMessages);
  const labels = useMemo<MediaTextLabels>(
    () => ({
      region: m.artistBio,
      editRegion: m.editBio,
      field: m.bio,
      sourceDialog: m.bioSource,
      sourceSummary: m.bioSourceSummary,
      add: m.addBio,
      edit: m.editBioShort,
      wrong: m.bioWrong,
      expand: m.expand,
      collapse: m.collapse,
      save: m.save,
      saving: m.saving,
      cancel: m.cancel,
    }),
    [m],
  );
  const admin: MediaTextAdmin | null =
    media === null
      ? null
      : { save: media.saveBio, saving: media.savingBio, reject: () => media.reject("bio"), hidden: media.hidden.bio, extraActions: <ModelFillAction controls={media.descriptionModel} /> };
  return <MediaTextBlock media={bio} admin={admin} labels={labels} />;
}
