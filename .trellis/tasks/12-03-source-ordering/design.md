# 设计：外部来源先后可调

主体见父任务 [design.md](../12-03-plugin-source-curation/design.md) 第 5 节。

## 存储

- 新表：

  ```sql
  curation_source_order(
    capability text,
    source text,
    position int,
    PRIMARY KEY (capability, source),
    UNIQUE (capability, position)
  )
  ```

  另记每种能力的版本号，例如 `curation_source_order_versions(capability, version)`。
- `capability` 取 `identification`、`cover_art`、`lyrics`、`artist_image`、`artist_bio`。
- 只存管理员调整过的能力。没有行的能力用默认先后；读取时把未出现的新来源按默认规则补到末尾，所以装插件时不必写表。
- 删除插件时，删掉它在各能力下的行。
- 迁移带回退 SQL，号取 main 当前值加一。

## 读取

- `curation.Sources` 提供 `Order(ctx, capability) []string`：取表里的先后，再把已注册但不在表里的来源按默认规则补上。
- 使用方：
  - `mediaFallback` 改为按 `Order` 依次问（内置来源不再固定第一）；
  - 艺人图文的取用；
  - 插件识别的插件先后（`identification` 去掉 MB 后的部分）。

## 字段显示

- 问题：`fieldresolve` 是纯函数包，不读库。
- 做法：
  - 外部层的排序改为按调用方传入的来源先后，在 `Object` 上加 `ExternalOrder []string`；
  - `backend/internal/catalog/internal/fieldlayers/refresh.go` 刷新时读识别先后传入；
  - 不在先后里的来源排在最后，同序时按字母序兜底。
- 先后变化后：把同一字段有两个以上外部来源值的发行标记刷新。查询依据是 `release_external_values` 与 `track_external_values` 按发行、字段计来源数大于 1。

## 接口

- `GET /api/v1/admin/curation/source-order`：返回 `items[{capability, version, sources:[{id, name, locked}]}]`。
- `PUT /api/v1/admin/curation/source-order/{capability}`：请求体 `{version, sources:[id…]}`。
  - 同源校验、管理员会话；
  - 列表须与当前来源集合相同；识别组 MB 须在第一位；
  - 版本不符返回 409 `order_conflict`。
- 录接口样本，含调整过与默认两种状态；过前端契约测试。

## 界面

- 位置：外部源设置页（`frontend/src/features/curation/components/curation-sources-section.tsx`）下加“先后”一节，每种能力一组。
- 行内显示来源名与上移、下移图标按钮。按钮在首行、末行时禁用；提示和读屏名写全来源名。
- 识别组 MB 行显示锁定图标，不给移动按钮。
- 交互：每次移动立即提交；成功不打扰；失败或冲突用顶部弹出提示，并回滚到服务器上的先后。
