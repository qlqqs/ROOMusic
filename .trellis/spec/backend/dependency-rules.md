# 后端依赖方向与分包增量

> 从[目录结构](./directory-structure.md)拆出：各包允许导入什么，以及搜索、艺人、播放区、DSP 等包拆出时的约定。

## Dependency Rules

Within a capability:

```text
transport -> application -> domain
                  |
                  v
                ports <- adapters
```

Go construction reverses the runtime dependency: `app` creates an adapter and
passes it through a consumer-owned port. Domain packages import only the standard
library and their own domain vocabulary where practical.

Across capabilities, call a published application contract or narrow port.
Never import another capability's `adapters`, `transport`, persistence row
types, or unexported policy package. Cross-capability orchestration belongs in a
clearly named application service, not a circular callback chain.

依赖方向由 `internal/app/dependency_rules_test.go` 强制：它读取每个 `internal/` 包的导入，要求
每个包在 `packageRules` 中声明允许依赖的内部包，以及是否可以使用 `net/http`（能力核心 `catalog`、
`library`、`parser` 不可以）。新增包必须先声明规则，测试才会通过；CI 的 `go test ./...` 会运行它。

`platform/pathutil` 只依赖标准库；`app` 和 `library` 共用其对尚未创建目录的真实路径解析。

`platform/workpool` 是只依赖标准库的机制包；`library` 与 `catalog/ingest` 可导入，不能把解析、诊断或 SQL 放入池实现。

`platform/revisioncache` 是只依赖标准库的机制包：按修订号缓存一份只读结果，后台单飞重建。`catalog`（浏览缓存）、`catalog/governance`（待认领集合）与 `inbox`（待处理索引）可导入；等待上限、重建间隔下限与失败日志由使用方给出，不把 SQL 或业务判断放进来。

`platform/shortcache` 是只依赖标准库与 `golang.org/x/sync/singleflight` 的机制包：合并同键的并发读取，成功结果短暂保存。`catalog/governance`（艺人候选计数）、`catalog/httpapi`（曲库计数）、`operations`（操作记录总数）、`curation/httpapi`（整理进度与分类）、`subsonic/httpapi`（扫描时的曲目数）与 `app`（后台队列）可导入；键与有效期由使用方给出，加载函数用 `context.WithoutCancel`，发起请求断开不影响同时等待的请求。不把 SQL 或业务判断放进来。 不随发起者取消由 `TestSharedReadsOutliveTheInitiatingRequest`（app）与 `TestScanStatusCountOutlivesTheInitiatingRequest`（subsonic/httpapi）覆盖。

`platform/weborigin` 是只依赖标准库的平台叶子包；`identity` 与 `platform/config` 允许导入它，共用来源解析与规范化。

C2 的 B3 拆包后，核心 `catalog` 只允许导入内部包 `catalog/internal/releasesql` 与 `platform/uuid`，
不导入 `operations`、`catalog/metadata`、`catalog/ingest` 或 `catalog/governance`。
`catalog/governance` 允许导入 `catalog`、`catalog/internal/releasesql`、`catalog/metadata`、`operations` 与 `platform/uuid`；
`catalog/httpapi` 与 `app` 增加对治理包的依赖，五种操作的撤销与展示实现由 `app` 从治理包注册。
`catalog/ingest` 的基础允许依赖为内部包 `catalog/metadata`、`platform/uuid` 与 `platform/workpool`（其余增量见下文），`library` 经它写入扫描结果。
`catalog/internal/releasesql` 仅允许导入 `catalog/internal/artistgraph` 与 `catalog/textnorm`，用于读取统一版本常量。核心、治理、ingest 与 releasesql 均不允许使用 `net/http`。

## M5 ④搜索包增量

`catalog/textnorm` 是纯叶子；`catalog/internal/writegate` 只提供事务 gate；`catalog/internal/searchindex` 的历史 allowlist 允许 textnorm 与 releasesql（当前实际依赖 textnorm/metadata，不导入 releasesql）；`catalog/maintenance` 只依赖 textnorm、searchindex、writegate。catalog 核心增加 textnorm/searchindex，ingest 与 governance 增加 searchindex/writegate；app 增加 maintenance。逐包 allowlist 由依赖测试维护，不允许通配放开 catalog 子树，core 仍不得导入 metadata/ingest/governance。完整在线协议见[搜索合同](./search-contracts.md)。

## M5 ⑤艺人包增量

`catalog/internal/artistgraph`仅依赖textnorm、metadata、searchindex、uuid，负责事实和派生，扫描读意图但不写意图。catalog核心、ingest、governance、maintenance可依赖它；searchindex新增metadata以拆多值署名。catalog核心增加writegate供personal窄公开入口，governance增加textnorm用于范围验证；app注入personal刷新函数，catalog/governance不反向导入personal。精确allowlist见依赖规则测试。

maintenance的原始名字工作量估计经`artistgraph.ArtistInputNameCost`窄端口，不能直接导入metadata或复制拆分算法。调整批处理时先跑`TestPackageDependencyDirections`，不得为纯函数复用扩张allowlist。

## ⑧古典作品叶子包

`catalog/classical` 只依赖标准库，公开作品编号解析、排序键、标题段切分与作品拆分纯函数；不读流派、数据库或容器。仅 `library/parser`（TIT1保护）和 `catalog/ingest`（候选作品分配）获准导入，精确登记于 `app/dependency_rules_test.go`，不扩大核心或其它能力的依赖范围。parser不再仅依赖metadata，作品标签读取仍在parser，扫描写入仍在ingest。

## 播放区 B1 增量

`zones/queue` 是只依赖标准库的队列叶子包；B1 在 `zones` 引入持久化，允许依赖 `catalog`、`platform/uuid`、`zones/queue`，不导入 listening 或 DSP。详见[播放区数据与队列合同](./zones-data-contracts.md)。

## 播放区 B2 增量

`zones` 增加控制 Service、渲染消费方端口、设备与命令、内部 hub；`zones/httpapi` 依赖 `identity`、`platform/httpserver`、`platform/uuid`、`zones`，负责控制接口、SSE、输出端认领/回报/释放与渲染流写出；在线租约、会话事件与计次策略仍属于 zones。
`zones/zonestest` 只依赖 zones 与标准库，拥有静音 WAV 假渲染器；生产 `app` 不允许导入此测试辅助包。
`app.New` 装配 Service 与路由，进程关停经 `WaitForZones` 等待 Service 关闭；真实 Renderer 未装配时不拿假渲染器顶替。服务端合同见[播放区服务端实现合同](./playback-zone-service-contracts.md)，对外协议见[播放区协议](./playback-zone-contracts.md)。

## DSP 第一批纯包合同

### 1. 范围

`dsp/leveling`、`dsp/fade`、`dsp/dither` 是只依赖标准库的算法叶子包；`dsp/chain` 只允许导入这些算法包，精确 allowlist 见依赖方向测试。不接数据库、播放区或前端；由 `playback/render` 的渲染会话调用。

### 2. 签名

- `chain.Build(Spec) (*Chain, error)` 装配 Headroom 与独立量化出口；`Chain.Process(*Buffer) *Buffer`、`Drain() *Buffer`、`Quantize([]byte, *Buffer) ([]byte, int)`、`Reset()`、`Steps() []SignalStep`。
- `chain.Wrap(Processor, Format, Format, SignalStep, bool) *Adapter`；适配器实现 `Node`，另提供 `Drain() *Buffer`。
- `leveling.Apply(samples [][]float64, regions *[]GainRegion, exact *bool)`；`GainRegion` 定义于 leveling，`chain.GainRegion` 是别名。调用方式为 `leveling.Apply(b.Samples, &b.Regions, &b.Exact)`，避免 leveling 反向导入 chain。

### 3. 合同

样本为 planar float64。适配器按流内绝对帧号映射区域，丢弃流头固有延迟，流尾喂零至总输出为 `floor(总输入 × 输出率 / 输入率)`；输入元数据保留至对应输出产生，不能以当前输入块的 `Exact` 冒充延迟输出的属性。`Drain` 分块返回，调用至 nil；返回缓冲只在下次调用前有效。容量增长后复用，不逐块分配。

增益由分析阶段算好，Choose 只选择、不再限峰值。Apply 清空区域，只有增益不等于 1 时清 Exact。Headroom 启用即清 Exact。量化直通条件为 `Exact && 0 < SourceBits && SourceBits <= OutputBits`，直通不推进 LFSR。Steps 只含构造时的节点，逐曲目的电平化/抖动显示由后续渲染会话添加。

### 4. 校验与错误

Build 的采样率/声道非正、输出位深非 0/16/24、启用的 Headroom 超出 −30…0 dB 或不符合 0.1 dB 步进，返回错误。共享链收到未施加区域、冲刷后未经 Reset 又 Process，以及纯算法的非法装配参数，视为程序错误并 panic；不作为用户输入边界使用。

### 5. 正常、基准与错误案例

正常：延迟处理器的输出沿用对应来源的元数据，尾部补齐真实输入的帧数。基准：16 位精确源经关闭 Headroom 的链输出 16/24 位时逐位还原。错误：在链头仍携带电平化区域，或把补零当成新输入计入长度。

### 6. 必需测试

独立测试 agent 补充：固定延迟与攒块冲刷、变率绝对边界、跨块 Exact/SourceBits、区域入口 panic、选择表与 Apply、淡化分块公式、LFSR/TPDF/量化、稳态分配。具体向量见三个任务设计的测试节；本次实现自查不代替算法单测验收。

### 7. 错误与正确调用

错误：循环复用未清空的 Regions，重复电平化；直接把 Exact 传给量化器而忽略降位深。正确：来源段先 Apply 清空区域，再进入共享链，使用 `Chain.Quantize` 判断逐位直通，流尾循环 Drain 并立即消费每块。

## DSP 渲染骨架增量（P-c）

`playback/render/ffmpeg` 是标准库叶子包；`playback/render` 只依赖 zones 端口、dsp 算法与 chain、ffmpeg 和 uuid，不反向导入 playback 或 catalog。app 通过 `OpenForRender` 与 catalog 的分析读取实现 TrackSource。生产装配使用真实 Renderer，测试假渲染器保留；关停先关闭 zones 再等待 Renderer 回收。派生已在 P-d 删除。详见[服务端渲染合同](./playback-render-contracts.md)。
