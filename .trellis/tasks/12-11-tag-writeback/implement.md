# 实施计划：整理结果手动写入文件标签

分工：后端由 Orca Codex 子代理实现（复杂任务 `gpt-6.2-astra` high），测试另派子代理；ADR、规范文字和界面由主代理完成。工作目录用 `orca worktree create` 新建任务分支 `feat/tag-writeback`，基线 main。

## 阶段 A：规则与依赖（主代理）

- [x] 写 ADR 0015，修订 product-goals、ADR 0002/0003 修订注、agent-and-operation-guidelines、README（design §1）。
- [x] 以源码引入 go-taglib v0.15.1 到 `backend/third_party/taglib/`，改胶水层按原 ID3v2 版本保存，写构建脚本重编 wasm 并记录 SHA-256（design §10.1）；确认 wazero v1.12.0 兼容，过依赖门禁。

## 阶段 B：写入核心（后端，复杂）

- [x] 迁移：`tag_writeback_files`、`tag_writeback_runs`（design §4.1）；同步诊断样本版本号。
- [x] 目录授权：`library_roots.tag_writeback_enabled`、授权接口、写入与恢复前复核、排除表登记（design §2.4）。
- [x] 取值与差异：按 design §2 从有效值算出每个文件要写的键值；过滤待核实；CUE、只读目录、不支持格式给出跳过原因。
- [x] 单文件写入：复制临时文件 → taglib 写 → 内容指纹核对 → fsync → rename → 登记（design §3），启动清理遗留。
- [x] 写后改基：列出所有按 size+mtime 判断有效性的记录并在同事务更新（design §4.2 末条）。
- [x] 恢复原标签（design §5）。
- [x] 协调：扫描锁、重做闸门、备份锁、目录行锁（design §6）。

审查点 B：主代理审改动；测试子代理补测试（合成样本，见下）。

## 阶段 C：扫描识别（后端，复杂）

- [x] 解析时查登记并换回原值；不一致则 superseded（design §4.2）。
- [x] 核对：写入一张专辑后跑增量扫描，扫描事实、`source_digest`、修正有效性、识别摘要、分析状态都不变。

审查点 C。

## 阶段 D：运行、接口、管家（后端）

- [x] 后台执行器、预览与运行接口、筛选范围的不分页 ID 读取（design §7）。
- [x] 管家三个工具与路由登记，重生成 `routes.json`（design §8）。

审查点 D。

## 阶段 E：界面（主代理）

- [x] 出设计稿（单张预览对话框、范围汇总、运行进度、恢复），用 Orca 内嵌页面给 qlqq 看，确认后实现（design §9）。
- [x] 实现并跑前端相关测试与 typecheck；新管家路由过覆盖测试。

## 阶段 F：规范与收尾

- [x] 新合同 `.trellis/spec/backend/tag-writeback-contracts.md`，更新 scan、audio-analysis、steward-runtime、library-scan-incremental 相关合同。
- [x] 用户文档：`docs/install-nas.md` 补目录授权说明与硬链接说明。

## 验证命令（只覆盖改动包）

- `cd backend && go test ./internal/library/... ./internal/tagwriteback/... -run 'TagWriteback|Writeback'`（包名以实现为准）
- 迁移往返与诊断样本：按 `docs/development-environment.md` 中迁移测试的单项命令。
- 集成：写入 → 增量扫描 → 断言无变化；未授权目录跳过、授权只读目录被拒、撤销授权后跳过；恢复 → 扫描 → 断言回到原标签；外部改标签 → superseded；中断续跑；取消；只读目录跳过；CUE 跳过；待核实值不写。用 `ROOMUSIC_TEST_RUN` 收窄。
- ID3 版本：v2.3、v2.4、无 ID3v2、v2.2 四种 MP3 合成样本，写入与恢复后版本符合 R12。
- 格式覆盖：MP3、FLAC、M4A（AAC/ALAC）、Ogg、Opus、WAV、AIFF、APE、WavPack、DSF、DFF 合成样本，用测试内 ffmpeg 生成或仓库已有 `parsertest` 夹具；不写 `music/`。
- 前端：改动组件的测试 + `typecheck`。
- 合入前：依赖门禁 + 改动包整包单测；推分支跑 CI。

## 风险与回滚点

- 写文件不可经数据库回滚：发版前必须在独立测试实例上用复制出的目录验过；不在 qlqq 的真实曲库上试写，除非 qlqq 当场指定目录并授权。
- 迁移可回退（新表独立）；功能入口下线即可停用。
- 识别逻辑出错会让模型重跑：阶段 C 的核对是合入门槛。
