# 设计

## 边界

- 参数（R1、R2）：只动内置库启动参数与部署文件的默认值；两容器外部库、CI 测试库不动。
- 迁移（R3、R5）：一条迁移，只有 `ALTER TABLE … SET (…)` 与 `DROP INDEX`，都是元数据操作，不重写表，单事务内秒级完成。
- 后台清理（R4）：放在 `catalog/maintenance` 的后台循环里，与投影构建共用同一条连接与节奏控制，不另起协程。

## 内存取值（R2）

```
可用内存 = min(MemTotal, cgroup 上限)        # 上限为 max 或大于 MemTotal 时忽略
shared_buffers = clamp(可用内存 / 8, 256MB, 2GB)，按 MB 向下取整
读不到 /proc/meminfo → 512MB（现默认值）
ROOMUSIC_PG_SHARED_BUFFERS 非空 → 原样使用
```

16 GB → 2GB，8 GB → 1GB，4 GB → 512MB，2 GB → 256MB。取值函数要能注入文件读取，便于单测。

## 旧构建清理（R4）

- 当前构建集合：`SELECT build_id FROM catalog_projection_state`（检索、艺人两行）。
- 找旧构建：沿主键 `(build_id, phase, subject_kind, subject_id)` 取一个不在当前集合里的 `build_id`，写成走索引的范围查询（例如 `build_id < 当前最小` 与 `build_id > 当前最小 AND build_id <> 其余` 分段，或 PG18 跳跃扫描能用上的形式），用 `EXPLAIN` 确认不是全表顺序扫描。
- 每批删一个旧构建里的至多 1 万行（`DELETE … WHERE ctid = ANY(ARRAY(SELECT ctid … LIMIT 10000))` 或按主键区间）；该构建的工作行删光后，同事务删它的 `catalog_projection_phases` 行（外键可延迟，顺序以先删工作行为准）。
- 节奏：只在投影构建空闲（当前构建已发布、没有待做阶段）时做，每批之间按现有 pacing 让出。

## 兼容与回退

- 回退迁移恢复索引、`RESET` 表参数。
- 参数回退：环境变量显式设回旧值即可；部署文件回到旧版本也恢复旧默认。
- 后台清理删的是不会再读的旧构建行，回退版本不受影响。
