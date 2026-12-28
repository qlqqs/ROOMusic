# 设计

- R1 缓存：沿用仓库已有的短时缓存与单飞写法（`curation/httpapi/handlers.go` 的 `progressCache`、`platform` 下的 shortcache 一类，实现时先找现成的复用）。缓存挂在装配层（`app/background_queues.go` 的 `backgroundQueues`，管家工具经同一个对象读取），失效入口由开始、暂停、重做、手动重查的处理器在提交后调用。
- R2 索引：一条迁移，只建部分索引；工作状态表的索引写明谓词与预计行数。
- R3 列表：两段式——第一段只选键与排序列做 `count` 与 `LIMIT/OFFSET`，第二段按页内键取重列，再按第一段顺序重排。
- R4 缓存清理：`readExpiry(path)` 读前 4 KB，`json.Decoder.Token()` 遍历顶层键，读到 `expires_at` 即返回；遍历到 `body` 或读完仍没有就退回 `readEntry`。

兼容与回退：迁移带 `.down.sql`；其余无数据形状变化。
