# 前端大库加载省渲染：执行计划

## 前置

- 基线：集成分支 `qlqqs/scale-200k`。分支 `qlqqs/scale-200k-frontend-loading`。只改 `frontend/`。

## 次序（实现代理）

1. 逐条核实 F5–F8，结论写进报告。
2. F7（最小）→ F6 → F5 → F8。
3. 规范。

## 验证（实现代理）

```bash
cd frontend
mise exec -- npm run typecheck
mise exec -- npm run lint
mise exec -- npx vitest run <改动文件对应的测试文件>
mise exec -- npm run build
```

不跑前端全套测试；构建前后各记一次入口块大小。

## 测试代理要补的用例

见 prd 验收一节。

## 回滚点

- 四条互不依赖，可分别回退。
