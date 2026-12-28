# 实施

通用约定见父任务的 `agent-guide.md`（`.trellis/tasks/12-28-scale-200k/agent-guide.md`）。

## 顺序

1. 实现代理：R1 的通用缓存 → 接入 `browseLibrary` → R2 紧凑存放（先写对照：改前后各排序输出一致）→ R5 → R3 → R6 → R4 → 同步规范。
2. 测试代理（另一个）：对照 prd 验收补用例；对照用例在测试里保留改前 SQL（旧写法）做参照。

## 注意

- 不改任何排序、过滤、可见性规则；结果差异只允许来自缓存滞后（B-A1、B-A2）。
- 读缓存的接口很多（`browse_albums.go`、`browse_tracks.go`、`browse_search.go`、`browse_genres` 一类），逐个确认只读、不修改缓存内容。
- 并发：后台重建与请求读取同时进行，缓存发布后只读，用指针原子替换。

## 验证

```bash
cd backend
mise exec -- go build ./...
mise exec -- go vet ./internal/catalog/... ./internal/subsonic/...
mise exec -- go test ./internal/catalog/... ./internal/subsonic/... -count=1
mise exec -- go test ./internal/app -run '^(TestPackageDependencyDirections|TestAPIEnums.*|TestTableOwnership.*)$' -count=1
python3 ../scripts/check-specs.py
# 测试代理：定向集成用例，名字用 go test -list 核对（Subsonic 浏览、search3、getArtists、专辑列表、最近新增）
sg docker -c "TMPDIR=$PWD/../temp/it ROOMUSIC_TEST_RUN='<用例名>' mise exec -- ../scripts/test-integration.sh"
```

## 回退

无迁移；回到旧版本即可。
