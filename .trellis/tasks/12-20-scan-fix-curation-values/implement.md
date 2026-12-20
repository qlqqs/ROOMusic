# 执行计划

先读 ../12-20-scan-fixes/agent-guide.md 和 implement.jsonl 列出的规范。

## 顺序

1. R10 边界函数及同类核对路径；
2. R9；
3. L8；
4. 静态检查三处；
5. 死代码与测试里的静态检查问题；
6. 契约文档。

## 测试代理重点

- R10 用表驱动单测，覆盖：
  - 四个反例；
  - 中日文值；
  - 目录号含连字符和空格的正常命中；
  - 值在开头或结尾。
- R9 用集成用例：写入待核实值 → 核实 → 范围整轮替换 → 断言仍是已核实。
- L8：构造全部重新修正中途出现 output_limit，断言已完成范围的状态与重做标记符合合同。
- 既有用例：
  - `grep -rln 'Unverified\|fill_verify\|verifyQuote\|output_limit' backend/internal --include=*_test.go`，按名字收窄后跑；
  - 涉及 curation 状态机的，用 `^TestPostgreSQLCuration` 前缀里相关的用例名。
