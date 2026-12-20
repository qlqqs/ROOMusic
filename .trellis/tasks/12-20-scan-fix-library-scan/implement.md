# 执行计划

先读 ../12-20-scan-fixes/agent-guide.md 和 implement.jsonl 列出的规范。

## 顺序

1. R2：会导致进程崩溃，先做。
2. R12a。
3. L4 与 L8a，两项都在 sidecar_lyrics 附近。
4. TagLib 缓存目录与上限。
5. L12、文档、死代码。

## 测试代理重点

- R2：构造同一目录多文件、带写回基线、外部改动的扫描。用 `go test -race` 跑涉及的单测；有集成用例就按名字跑。
- R12a：合成上万条 GENRE 注释的 FLAC 或解析输入，断言结果和耗时上界。
- L4：符号链接、FIFO 当作侧车歌词或封面时，扫描既不跟随也不阻塞。
- L8a：大小写不同、NFC 与 NFD 不同的歌词文件名，写回判断与扫描一致。
- TagLib：
  - 缓存目录在数据目录下；
  - 超时取消生效，可用很短的超时加正常文件，或测试替身。
- 既有用例：
  - `grep -rln 'writebackDirectory\|youngUntil\|SplitGenres\|sidecar' backend/internal` 找出相关用例；
  - 写回相关的集成用例按 `^TestPostgreSQLTagWriteback` 前缀跑；
  - 再 grep `finishTagWritebackRun` 等调用方，见合入门禁的经验。
