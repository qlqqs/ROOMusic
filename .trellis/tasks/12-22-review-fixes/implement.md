# 实施

## 顺序

1. **后端实现**（子代理，分支 `qlqqs/review-fixes-backend`）：R2、R9、R11、R12、R13。不写新测试，只改因签名变化编不过的旧测试。
2. **前端实现**（主代理，分支 `qlqqs/review-frontend`）：R1、R3–R8、R10，各带用例。先写用例看它失败，再改。
3. **后端测试**（另一个子代理，同一后端分支，等第 1 步审阅后）：R2、R9、R11、R12、R13 的用例；三种操作记录的 API 样本。
4. 主代理审阅，合进集成分支，更新规范。

## 后端用例

| 要求 | 用例放哪里 | 断言 |
|---|---|---|
| R2 UPnP | `internal/devices/upnp/output_playback_integration_test.go` | 调音量被拒后仍推流并开始播放；推流被拒后播放区收到流中断，三次后出现故障；暂停被拒后发停止，继续播放时重新推流 |
| R2 Sonos | `internal/devices/` 现有 Sonos 集成用例旁 | 主房间调音量被拒后仍推流 |
| R2 Cast | `internal/devices/cast/output_test.go` | `INVALID_REQUEST` 不结束输出；`LOAD_FAILED` 报流中断 |
| R2 AirPlay | `internal/devices/output_airplay_test.go` | 音量返回 453 之类不结束输出，454 仍按中断处理 |
| R9 | `cmd/roomusic/main_test.go` | 默认日志器写的内容进应用内日志 |
| R11 | `internal/devices/slimproto/discovery_test.go` | 两张网卡一张绑不上，另一张照常应答；全绑不上时返回错误 |
| R12 | `internal/identity/throttle_test.go` | 同一来源换用户名并发，核对中的数量不超过名额；释放后排队的继续 |
| R13 | 迁移重放用例与 `internal/zones` 设置用例 | 旧值被改成 `none`；再提交 `dsd` 被拒 |
| R1 样本 | `internal/app/artist_samples_integration_test.go:747` 附近 | 录图片、简介、对应三类及其撤销 |

## 前端用例

`governance/change-summary.test.ts`、`governance/api/decoders.test.ts`、`player/zones/controller.test.ts`、`player/zones/output-lock.test.ts`、`player/zones/zone-store.test.ts`、`library/upload-queue.test.ts`、`steward/run/run-store.test.ts`、`steward/components` 的结束说明用例、`player/components/player-ui.test.tsx`。审查时的复现在 `temp/code-review-20261222/frontend/repro/`。

## 验证命令

只跑改动涉及的包，按用例名收窄集成测试。

```bash
cd backend
mise exec -- go build ./...
mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1
mise exec -- go test ./internal/devices/... ./internal/identity ./internal/zones ./internal/dsp/src ./internal/playback/render ./cmd/roomusic -count=1
ROOMUSIC_TEST_RUN='<新用例名>' ../scripts/test-integration.sh
cd ../frontend
npx vitest run <改动涉及的测试文件>
npm run typecheck && npm run lint
```

## 回退

各批单独提交，出问题回退对应提交。迁移 `0194` 只改值不改结构，回退代码后旧值不恢复，播放效果不变。
