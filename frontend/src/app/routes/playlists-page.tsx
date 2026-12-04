import { PlaylistsView } from "../../features/personal";
import { Page } from "../../shared/ui";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 我的歌单：列表与新建都在 personal；page 来自地址。 */
export function PlaylistsPage({ page }: { page: number }) {
  const m = useMessages(routeMessages);
  return (
    <Page title={m.playlists}>
      <PlaylistsView page={page} />
    </Page>
  );
}
