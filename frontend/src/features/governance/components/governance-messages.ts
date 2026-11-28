// 管理员对发行的写操作按错误码覆盖的文案：界面按错误码选文案，不比较后端 message 的字符串；
// 没有列出的错误码（例如 invalid_correction，后端给出的是具体的、可以直接展示的说明）显示后端的安全 message。

export const governanceFailureMessages = {
  revision_conflict: "这张专辑刚被修改过，页面已刷新。请核对当前内容后再操作。",
  idempotency_conflict: "操作冲突了，请再试一次。",
  not_found: "这个版本已经找不到了，可能刚重新扫描过。",
  group_not_found: "目标专辑已不存在，或者没有可见的版本。请重新搜索。",
  not_in_group: "这个版本已经不在这张专辑里了，页面已刷新。",
  same_group: "这个版本已经在这张专辑里了。",
  already_alone: "这个版本已经是独立专辑，不需要再移出。",
  no_changes: "没有需要修改的内容。",
  not_revertible: "这条记录不能撤销。",
  already_reverted: "这条操作已经撤销过了，记录已刷新。",
  revert_conflict: "这张专辑之后又被修改过，不能撤销这一条。只有最近一次修改可以撤销。",
  issue_changed: "扫描刚刚改变了这个问题，已重新读取，请看过之后再核对。",
  release_merged: "其中一个版本已经并入了别的版本，页面已刷新。",
  merge_chain: "要并入的版本已经有别的版本并入它。请把它们都并到同一个版本，或者先撤销那次合并。",
  release_too_large: "合起来的碟或曲目太多了，超过了一个发行的上限。",
  merge_changed: "预览之后又有扫描或修改，已重新读取，请看过新的预览再并入。",
  forbidden: "你没有权限做这个操作。",
} as const;

// 艺人的治理（M5 ⑤）：同样按错误码选文案。
export const artistFailureMessages = {
  revision_conflict: "这位艺人刚被修改过，页面已刷新。请看过之后再操作。",
  idempotency_conflict: "操作冲突了，请再试一次。",
  not_found: "这位艺人已经找不到了。",
  same_artist: "不能把艺人并入自己。",
  artist_redirected: "这位艺人已经并入了别的艺人，页面已刷新。",
  artist_scope_changed: "刚才的预览已经过时，已重新读取，请再确认一次。",
  artist_scope_too_large: "一次涉及的曲目太多了，请分几次做。",
  artist_catalog_not_ready: "艺人信息正在整理，请稍后再试。",
  invalid_artist_name: "名字不能为空，也不能太长。",
  no_changes: "没有需要修改的内容。",
  alias_exists: "这位艺人已经有这个名字了。",
  alias_in_use: "这个别名正被用作默认名称，先换一个默认名称再删。",
  alias_not_found: "这个别名已经不在了，页面已刷新。",
  forbidden: "你没有权限做这个操作。",
} as const;
