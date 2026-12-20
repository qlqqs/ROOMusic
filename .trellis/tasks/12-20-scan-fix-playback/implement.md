# 执行计划

先读 ../12-20-scan-fixes/agent-guide.md 和 implement.jsonl 列出的规范。

## 顺序

1. R6，会结束正在进行的播放，先做。
2. L3，在同一个 airplay 文件里。
3. R12b。
4. L4。
5. L5、L6。
6. D7。
7. 死代码。

## 测试代理重点

- R6：
  - ptp 引擎的单测：模拟网卡集合变化，断言对端表不经过空表，未变网卡的对端保留。
  - sender 的单测：时钟检查失败 1 次、2 次不结束，3 次才结束，成功后计数清零。
  - 不要在本机绑 319/320，本机生产占用着它们。用测试替身或随机端口。
- R12b：并发请求多张大图时，同时解码的数量不超过上限。可用测试钩子或计数替身。
- L5：卷积输出与改动前逐样本一致，用现有参考数据或固定随机输入对比。
- L6：长时间模拟后检查点数量有上界，补偿结果不变。
- D7：
  - 跑路由与样本相关用例：`go test ./internal/app -run '^TestStewardAPIRouteCoverage$'`；
  - 样本用例按名字跑；
  - 前端契约测试 `npx vitest run src/test/api-contract.test.ts`。
- 既有用例：`grep -rln 'errLinksChanged\|clockLost\|refreshClock\|imagefit\|LifecycleReader\|drift' backend/internal --include=*_test.go`。
