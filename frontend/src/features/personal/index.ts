// personal 的公开入口：“我的音乐”各页（我喜欢的音乐、我的收藏、我的评分、我的歌单）的内容、侧栏的歌单列表与歌单封面，各处共用的心形与星级、批量收藏与评分状态范围、“添加到歌单…”与新建歌单对话框，
// “播放全部”候选的读取，跨标签页的刷新与查询键；集合页的页头与曲目表（播放历史也用）。播放、曲目行的组合与页面路由由 app 负责；personal 不导入 player、listening。
export { FavoriteButton, type FavoriteTarget } from "./components/favorite-button";
export { useFavoriteMenuAction } from "./components/favorite-menu-action";
export { FavoriteStatusScope } from "./components/favorite-status-scope";
export { RatingStatusScope, useRatingStatus } from "./components/rating-status-scope";
export { RatingControl, type RatingTarget } from "./components/rating-control";
export { RatingBadge } from "./components/rating-badge";
export { useRatingMenuAction } from "./components/rating-menu-action";
export { useRatingPopover } from "./components/rating-popover";
export { AddToPlaylistButton } from "./components/add-to-playlist-button";
export { AddToPlaylistDialog } from "./components/add-to-playlist-dialog";
export { CreatePlaylistDialog } from "./components/create-playlist-dialog";
export { FavoritesView, type FavoritesTab } from "./components/favorites-view";
export { LikedTracksView } from "./components/liked-tracks-view";
export { RatingsView, ratingsSearch, type RatingsTab } from "./components/ratings-view";
export { PlaylistsView } from "./components/playlists-view";
export { PlaylistCover } from "./components/playlist-cover";
export { PlaylistDetailView } from "./components/playlist-detail-view";
export { CurrentTrackScope, TrackTable, TrackTableRow, type TrackTableDetail } from "./components/track-table";
export { CollectionHero, IconCover, SongsHeading } from "./components/collection-hero";
export { usePersonalQueue, type PersonalQueueSource } from "./hooks/use-favorites";
export { usePlaylists } from "./hooks/use-playlists";
export type { RatingFilter, RatingSort } from "./api/ratings";
export { PERSONAL_TRACK_LIMIT, type RatedTrackDTO, type FavoriteTrackDTO, type PersonalQueueDTO, type PlaylistItemDTO, type PlaylistSummaryDTO } from "./api/decoders";
export { queuePlaylistName } from "./playlist-name";
export { PersonalSync } from "./sync";
export { personalKeys } from "./query-keys";
