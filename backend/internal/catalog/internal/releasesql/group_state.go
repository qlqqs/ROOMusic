package releasesql

// SavedAlbumGroup 判断入口是否承载用户已保存的状态，供本地归组选择目标、锁定入口后复核。
const SavedAlbumGroup = `(release_groups.default_release_id IS NOT NULL
 OR EXISTS (SELECT FROM favorite_albums WHERE group_id=release_groups.id)
 OR EXISTS (SELECT FROM rating_albums WHERE group_id=release_groups.id))`
