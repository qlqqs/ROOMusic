# 执行

1. 集成分支 `task/ci-green`（基于 main 049bf291 之后的 43354ddd…2b2fa2bb）。共用夹具与格式修复已提交 9b92dbb2。
2. 四个 Codex 子代理各在自己的工作目录，从 `task/ci-green` 分支：
   - app：`internal/app` 94 个用例（astra）
   - catalog：`internal/catalog/**` 54 个（astra）
   - rest：steward、curation/program、library、listening、personal、platform/postgres、cmd 54 个（astra）
   - e2e：端到端与真实播放（sol）
   前端单测 10 条由主代理修。
3. 各自只跑本组失败用例（`itest.sh` 排队等全局锁）；主代理验收后合入集成分支。
4. 集成分支推到 GitHub 跑一次 CI（全量验证由 CI 承担），通过后合入 main、推送、等 main 的 CI，`scripts/release-check.sh v0.8.4`，打标签推送。
