import { AlbumListView, LibrarySwitch, type AlbumSearch, type ReleaseGroupSummaryDTO } from "../../features/catalog";
import { useViewerScope } from "../../features/auth";
import { AlbumListTagWriteback } from "../../features/tagwriteback";
import { Page } from "../../shared/ui";
import { AlbumCardPlay } from "./album-card-play";
import { useMessages } from "../../shared/i18n";
import { routeMessages } from "./messages";

/** 卡片封面上的播放键：模块级的稳定引用，网格不因它重绘。 */
const renderAlbumPlay = (group: ReleaseGroupSummaryDTO) => <AlbumCardPlay group={group} />;

/** 专辑：所有登录用户都能浏览；搜索与筛选来自地址（路由已校验），管理员只在空库时多一条去扫描目录的提示，工具条末尾多一个写入文件标签。卡片的播放键由这里组合；窄屏标题上方有专辑 / 歌曲切换。 */
export function AlbumsPage({ search }: { search: AlbumSearch }) {
  const m = useMessages(routeMessages);
  const { viewer } = useViewerScope();
  return (
    <Page width="browse" title={m.albums} back={<LibrarySwitch current="albums" />}>
      <AlbumListView
        search={search}
        isAdmin={viewer.role === "admin"}
        renderAlbumPlay={renderAlbumPlay}
        toolbarEnd={viewer.role === "admin" ? <AlbumListTagWriteback q={search.q} attention={search.attention} /> : undefined}
      />
    </Page>
  );
}
