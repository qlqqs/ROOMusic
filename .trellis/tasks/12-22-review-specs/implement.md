# 实施

主代理做，不派子代理。

1. 分支 `qlqqs/review-specs`，先拆分并改链接，一次提交，只搬不改。
2. 加检查脚本与 CI 步骤，一次提交。
3. 改正两份目录说明与索引，一次提交。
4. 前三批合进集成分支后，把行为变化写进拆好的规范。

## 验证命令

```bash
python3 scripts/check-specs.py
cd backend && mise exec -- go test ./internal/catalog/stewardtools -run 'Filter' -count=1
```

## 回退

纯文档，直接回退提交。
