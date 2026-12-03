// 管理员对发行的写操作按错误码覆盖的文案：界面按错误码选文案，不比较后端 message 的字符串；
// 没有列出的错误码（例如 invalid_correction，后端给出的是具体的、可以直接展示的说明）显示后端的安全 message。

export const governanceFailureMessages = {
  revision_conflict: "此专辑已被修改，页面已刷新。请核对当前内容后再操作。",
  idempotency_conflict: "操作冲突，请重试。",
  not_found: "此发行已不存在，可能已重新扫描。",
  group_not_found: "目标专辑已不存在，或没有可见的发行。请重新搜索。",
  not_in_group: "此发行已不在该专辑中，页面已刷新。",
  same_group: "此发行已在该专辑中。",
  already_alone: "此发行已是独立专辑，无需移出。",
  no_changes: "没有需要修改的内容。",
  not_revertible: "此记录无法撤销。",
  already_reverted: "此操作已撤销，记录已刷新。",
  revert_conflict: "此专辑之后已被修改，无法撤销此条记录。只有最近一次修改可以撤销。",
  issue_changed: "扫描改变了此问题，已重新加载，请查看后再核对。",
  release_merged: "其中一个发行已并入其他发行，页面已刷新。",
  merge_chain: "要并入的发行已有其他发行并入。请将它们都并入同一个发行，或先撤销那次合并。",
  release_too_large: "合并后的碟或曲目过多，超过了单个发行的上限。",
  merge_changed: "预览后有新的扫描或修改，已重新加载。请查看新的预览后再并入。",
  forbidden: "你没有执行此操作的权限。",
} as const;

// 艺人的治理（M5 ⑤）：同样按错误码选文案。
export const artistFailureMessages = {
  revision_conflict: "此艺人已被修改，页面已刷新。请查看后再操作。",
  idempotency_conflict: "操作冲突，请重试。",
  not_found: "此艺人已不存在。",
  same_artist: "无法将艺人并入自身。",
  artist_redirected: "此艺人已并入其他艺人，页面已刷新。",
  artist_scope_changed: "之前的预览已过期，已重新加载，请重新确认。",
  artist_scope_too_large: "单次涉及的曲目过多，请分多次操作。",
  artist_catalog_not_ready: "艺人信息正在整理，请稍后重试。",
  invalid_artist_name: "名称不能为空，也不能过长。",
  no_changes: "没有需要修改的内容。",
  alias_exists: "此艺人已有该名称。",
  alias_in_use: "此别名正被用作默认名称，请先更换默认名称再删除。",
  alias_not_found: "此别名已不存在，页面已刷新。",
  forbidden: "你没有执行此操作的权限。",
} as const;
