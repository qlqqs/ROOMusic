# 专辑类型真机验收（2026-11-28）

## 部署

- 版本：0.8.3-130-gf6179d61（本地镜像 local-f6179d61）。
- 部署前备份：`/opt/roomusic/backups/pre-local-f6179d61-20261128-035035.dump`，`pg_restore --list` 可读，共 135 张表的数据。
- 迁移到 115。部署后自动跑了一次全库重新解析（解析版本 9），用时 12 秒。

## 结果（A10）

- **补齐：**
  - 37 个已匹配发行全部写入类型，来源都是“MusicBrainz 发行组类型”；
  - 共用到 31 个发行组，每组只查一次，部署后约 1 分钟跑完；
  - 未匹配、冲突的 18 个发行没有类型，页面不显示这一行。
- **分布：** Album 21，Single 11，EP + Soundtrack 2，EP 1，Album + Live 1，Album + Soundtrack 1。
- **抽查：**
  - 单曲：《打上花火》是 Single；
  - EP：《Grimgar, Ashes And Illusions ENCORE》是 EP；
  - 现场专辑：Travis《Live at Glastonbury ‘99》是 Album + Live；
  - 原声：《エリア８８》是 Album + Soundtrack；
  - 类型均与 MusicBrainz 发行组一致。
- **标签补缺：**
  - 曲库 473 个音频文件里，没有一个带 RELEASETYPE、RELEASE_TYPE 或 MusicBrainz Album Type 标签，扫描层类型为 0；
  - 这是曲库本身的情况，不是缺陷；
  - “未匹配但带标签”这项抽查在真机上无样本，由定向测试覆盖（A3、A4）。
- **错连：**
  - 部署前后逐条比对识别结论，原有 36 个匹配全部不变；
  - 唯一的变化是 Travis《L.A. Times》从排队中变为按条码认到版本，属于正常的排队推进；
  - 错连为 0。
- **界面：** 用只读账号看专辑页：
  - “发行信息”和“此版本”里显示“类型：Album + Live”“EP + Soundtrack”“Single”，带“自动补全”标记；
  - 没有类型的专辑不出现这一行。

## 测试

- 子代理跑过：
  - 3 组单测；
  - 6 个定向数据库用例，名字含 AlbumType，覆盖 A1–A7；
  - 按名字重录 307 个接口样本。
- 主代理合入时跑了：
  - `go build ./...`；
  - 依赖方向门禁；
  - 前端 typecheck 和 lint；
  - 引用改动样本的 21 个前端测试文件。
- 没有跑全量测试。

## 顺带修正

- 规则 113 任务提高了规则版本，但没有重录样本，main 上 7 个样本仍写着 112。本次改成了 113。
