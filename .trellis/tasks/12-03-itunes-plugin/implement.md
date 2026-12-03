# 实施清单：iTunes 示例插件

通用流程见父任务 [implement.md](../12-03-plugin-source-curation/implement.md) 第 3 节。插件实现交 Codex `gpt-6.2-sol`（high），测试由另一个子代理写。开始前确认 ABI 扩展已合入 main。

## 步骤

1. [ ] **核对官方文档**：对照 Apple 官方文档核实接口参数、字段、限速与使用条款，结论写进 README。
2. [ ] **插件工程**：清单、四项能力、商店选择、专辑编号带商店前缀、返回码。
3. [ ] **合成数据**：模拟上游加 iTunes 形状的合成响应与路由。
4. [ ] **测试**（由另一个子代理写）：
   - 宿主侧定向集成用例：安装插件，跑专辑搜索、双碟曲表、曲目搜索、封面回显、无结果、限流；
   - 插件内单测：商店选择、编号拆分。
5. [ ] **README**：构建、打包、安装、限速、条款。
6. [ ] **手动冒烟**：只在本机对真实接口查两三张已知专辑，记录结果；不进 CI、不提交真实响应。
7. [ ] **生产验收**（插件识别与资源核对部署后）：
   - 升级本机生产实例前征得用户同意，按本机生产升级步骤操作，并先备份数据库；
   - 在设置页上传安装、启用插件；
   - 观察一轮：按 prd 验收 3 报数字；定向样本逐张对照显示；
   - 结果写进父任务记录。

## 验证

```bash
(cd backend/plugins/examples/itunes && GOOS=wasip1 GOARCH=wasm mise exec -- go build -buildmode=c-shared -o plugin.wasm .)
(cd backend/plugins/examples/itunes && mise exec -- go test ./...)
ROOMUSIC_TEST_RUN='<本任务新增的 iTunes 插件用例>' ./scripts/test-integration.sh
(cd backend && mise exec -- go test ./internal/app -run '^TestPackageDependencyDirections$' -count=1)
```

## 回退点

- 插件是独立示例，回退提交即可。生产上停用或删除插件，按来源整批撤销它的写入。
