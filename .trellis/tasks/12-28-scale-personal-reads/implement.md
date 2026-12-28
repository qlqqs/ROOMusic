# Subsonic 个人数据读取省查询：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-personal-reads`。无迁移。
- 与 browse-cache 都改 `subsonic/httpapi/`，在 browse-cache 合入集成分支之后开工。

## 次序（实现代理）

1. R4：先核对 `audio` 调用链用到的摘要字段，写进报告；在 `catalog` 加轻查询，可见性条件与 `loadTrackSummariesSQL` 共用一处定义。
2. R3：`personal` 新增歌单封面只读方法，`browse_cover.go` 改用它。
3. R2：`personal` 新增 Subsonic 用的全部歌单读取，`playlists.go` 改用它。
4. R1：`personal` 新增一个快照内读取三种收藏的方法（或让现有方法支持“全部”），`favorites.go` 改用它。
5. 规范。

## 验证（实现代理）

```bash
cd backend
gofmt -l <改动的文件>
mise exec -- go build ./...
mise exec -- go vet ./internal/personal/... ./internal/subsonic/... ./internal/catalog/
mise exec -- go vet -tags integration ./internal/personal/... ./internal/subsonic/... ./internal/catalog/
mise exec -- go test ./internal/personal/... ./internal/subsonic/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
```

经 `scripts/test-integration.sh` 跑 Subsonic 收藏、歌单、封面、音频相关的定向集成用例。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 四处改动互不依赖，可分别回退。
