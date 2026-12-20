# 执行计划

先读 ../12-20-scan-fixes/agent-guide.md（通用约定、验证命令、报告格式）和 implement.jsonl 列出的规范。

## 顺序

1. R1 拆批：最高优先，先做完再做别的。
2. R8 短重试。
3. L10 预留，L6 上限来源，两项一起做。
4. L7 额度调高释放。
5. L9 探测。
6. L11 冷却。
7. 同步规范、ADR。

## 测试代理重点

- R1：模拟 provider 整批返回普通 400。核对四点：
  1. 拆单项后的结果；
  2. 单项搁置；
  3. 第十项相同拒绝时转 configuration；
  4. 手动重试不回到循环。
- R8：先返回 429 带 retry-after，再返回成功，核对没有进入全局暂停。
- L6/L10：额度临界时并发请求，核对不超支；截断按上限来源分类。
- L9：探测期间数据库没有持锁事务，可用 pg_stat_activity 或测试替身观察。
- 既有用例：
  - 先 `grep -rln 'request_rejected\|SingleAttempt\|SetModelFailure' backend/internal`，找出涉及的集成用例；
  - 再按名字收窄，用 `ROOMUSIC_TEST_RUN` 跑；
  - 用到 `enableCurationForTest` 等共用入口时，留意默认开关。
