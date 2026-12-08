# Journal - qlqq (Part 3)

> Continuation from `journal-2.md` (archived at ~2000 lines)
> Started: 2026-12-08

---



## Session 119: 移除曲库目录
<!-- trellis-session: v=2 fp=63de135a3e456d32 -->

**Date**: 2026-12-08
**Task**: 移除曲库目录
**Branch**: `main`

### Summary

已停用目录可移除：DELETE /api/v1/library-roots/{id} 同事务删曲目、变空发行与组及个人数据、修正与整理结果，播放队列交 zones 同事务处理并提交后发布，迁移 0167；前端菜单加警示色“移除目录”、确认框（CountLead、红色 danger 按钮、不确定时同键重试、结束后刷新内容）。集成复测 67 顶层/177 子测试通过，SlimProto 因 3483 被生产实例占用未跑。扫描提速任务已同意改用 0168。

### Git Commits

| Hash | Message |
|------|---------|
| `7c9ce6ce` | feat(library): 移除已停用的曲库目录 |
| `7345c6c9` | feat(frontend): 曲库目录菜单加“移除目录”与确认框 |

### Status

[OK] **Completed**


## Session 120: 扫描提速第三轮合入
<!-- trellis-session: v=2 fp=32e7324b6fe9519f -->

**Date**: 2026-12-08
**Task**: 扫描提速第三轮合入
**Branch**: `perf/scan-round3`

### Summary

保存阶段只按变化刷新投影、反馈按批、进度异步提交与暂存回收、收尾暂缓匹配改等值连接；10 万首 S1 6:59、S2 4:32、S3 0:47、S4 0.65s，均达标；CI 三轮后全绿并快进合入本地 main

### Main Changes

- C2 修复：批末角色保护用本批主署名，显示艺名由艺人投影写回
- 收尾成员签名暂缓匹配改等值连接（8 万文件×1.8 万未读从 25 分钟降到 0.8 秒）
- 补迁移 0167 回退往返数据；重做等价与插件重查用例改用程序时钟逐轮驱动

### Git Commits

| Hash | Message |
|------|---------|
| `ef85eccd` | docs(spec): 重做用例用程序时钟逐轮放行 |

### Testing

- [OK] CI run 48080471876 全绿（分片 2/10 首次因测试库连接耗尽失败，重跑通过）

### Status

[OK] **Completed**

### Next Steps

- 发版时写升级注意：0168 UNLOGGED、异步提交、全量扫描不再修复未变专辑投影
