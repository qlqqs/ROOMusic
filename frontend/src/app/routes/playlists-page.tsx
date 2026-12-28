import { PlaylistsView } from "../../features/personal";
import { StewardPlaylistButton } from "../../features/steward";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 我的歌单：列表与新建都在 personal；page 来自地址；“用 AI 生成歌单”来自管家。 */
export function PlaylistsPage({ page }: { page: number }) {
  const m = useMessages(routeMessages);
  return (
    <Page width="browse" title={m.playlists}>
      <PlaylistsView page={page} generate={<StewardPlaylistButton />} />
    </Page>
  );
}
