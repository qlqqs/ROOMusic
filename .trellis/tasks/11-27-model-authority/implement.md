# 执行计划

- 第 0 步试填命令与第 1 步软差异规则：依据 `design.md` 第 1、2 节；
- 第七轮程序规则批（P1、P2）：依据 design 3.4；
- 第八轮修正层第一版（C1、C2）：依据 design 3.1.1。

## 分工

| 线 | 内容 | 实现 | 测试 | 工作目录与分支 |
|---|---|---|---|---|
| R1 | 第 1 步后端：冲突分档、正面下限、三类收紧（含“写法不同”的限定和模型线索路径的专辑名核对）、打平多碟、单首离群、长曲封顶、认到组或版本、版本字段分两步写、精确命中替换、线索次数 15 且重试不计、匹配结果新字段、部分覆盖放宽（1.11）、中日文比对不计空格（1.12）、`MatchRuleVersion` 109 与按模型线索匹配的发行重查（1.10）、“放宽规则匹配”的列表与撤销接口 | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high | `ma-r1`，`feat/ma-r1` |
| R2 | 第 1 步前端：匹配详情的“接受的差异”与“按模型线索找到”、新冲突码与 `request_limit` 文案、“放宽规则匹配”一行（查看、整批撤销、只撤版本存疑、撤销提示）、“版本存疑”筛选 | 主代理 | 主代理（前端用例） | 依赖 R1 的接口，R1 合入后在 main 上做 |
| T0 | 第 0 步试填命令 `roomusic curation fill-trial`：选样、按目录组织输入、零工具批量调用、出处核对器、报告；可选 `--probe-hints` | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high | `ma-t0`，`feat/ma-t0` |
| L | 模型用量上限与思考强度（design 6）：输出不设上限、单次请求只算输入且默认 27.2 万、运行累计 200 万、会话上下文 27.2 万、思考强度设置与各协议映射、强制工具被拒时改 auto、迁移 0110 | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high | `ma-limits`，`feat/model-limits`；前端（思考强度一行、`context_limit` 文案、单次请求文案）由主代理在 L 合入后做 |

R1 与 T0 并行，各用独立工作目录，用 Orca 编排（实现 → 测试，按依赖）。

## 约束（写进每份任务说明）

- 开头写：`Active task: .trellis/tasks/11-27-model-authority`，再加“你是已授权的子代理，不创建 Trellis 任务、不询问，直接执行”。
- 实现代理不写新测试，测试代理不改生产代码。
- 不提交 Git。
- **T0 只读：**
  - 不写库，不计入每日用量；
  - 不读、不打印密钥，模型调用走实例内现有的整理模型配置；
  - 报告写到数据目录下的文件。
- **R1 的规则改动对所有用户生效。** 不针对本机曲库调参，测试数据用合成样本。

## 验证（按改动收窄）

- 构建与依赖门禁：
  ```bash
  cd backend && go build ./...
  go test ./internal/app -run '^TestPackageDependencyDirections$'
  ```
- 改动包整包单测，至少包括：
  - R1：`./internal/curation/program/...`、`./internal/curation/...`、`./internal/sources/...`；
  - T0：新命令所在包、`./internal/curation/...`。
- R1 集成测试，用 `ROOMUSIC_TEST_RUN` 收窄：
  - 新增用例；
  - 整理链反例（V17）与匹配相关的现有用例；
  - 接口样本按需重录：`ROOMUSIC_UPDATE_API_SAMPLES=1`，检查 diff。
- R2：`cd frontend && npm run lint && npm run typecheck`，再跑改动组件与契约测试。
- T0：命令的单测与一次合成数据集成运行，用模拟上游代替真实模型。

## 第七轮：程序规则批

| 任务 | 内容 | 实现 | 测试 | 工作目录与分支 |
|---|---|---|---|---|
| P1 | design 3.4.1–3.4.3：名字查询截断时改查发行组；目录号比对忽略分隔符（1.14）；`MatchRuleVersion` 110 | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high | `ma-p1`，`feat/ma-p1` |
| P2 | design 3.4.4：关掉识别判断的模型路由，界面同步。<br>- 后端：`concludeMatch` 不再置 `Route=select`；`MatchRuleVersion` 111，已有的识别待定项随重新识别结清；模型线索与复核的代码保留一个版本。<br>- 前端：“模型判断”卡片里“程序定不了的交给模型”一句改为收尾核对的说法。 | Codex `gpt-6.2-sol` high；前端由主代理做 | Codex `gpt-6.2-sol` high | 可与 P1 上线并行开发，P1 真机验收后再上线 |

验证：
- P1：`go test ./internal/curation/program ./internal/sources/musicbrainz`，加上受影响的集成用例。用合成数据构造三种情形：
  - 超页的大发行组；
  - 同名单曲组与专辑组；
  - 三个以上同名发行组。
- 接口样本中如有新冲突码或快照字段，录到对应状态。
- 合入前跑依赖门禁和改动包整包单测。

上线：
- 构建镜像，备份数据库，升级生产。
- 按 3.4.3 做真机验收，写入 `research/`。

## 第八轮：修正层第一版（第 2 步）

| 任务 | 内容 | 实现 | 测试 | 工作目录与分支 |
|---|---|---|---|---|
| C1 | design 3.1.1 A–G 的后端：<br>- 修正范围表及其维护；<br>- 调度器的 `correction` 类别；<br>- 提示词与核对器；<br>- 写入与取值、识别接入、拒绝率闸门、接口；<br>- 本地辅助收窄到结构，去掉识别等待；<br>- 迁移 | Codex `gpt-6.2-astra` high | Codex `gpt-6.2-sol` high | `ma-c1`，`feat/ma-c1`，基于 P1 合入后的 main |
| C2 | 前端：<br>- “模型修正”一行：数量、待修正、搁置与重试、查看、整批撤销；<br>- 契约登记 | 主代理 | 主代理（前端用例） | C1 合入后在 main 上做 |

先后：
- C1 与 P1 上线、P2 并行开发。
- P2 先合入，C1 合入时解决 `release_route.go` 的小冲突。

验证：
- C1：
  - 改动包整包单测：`./internal/curation/...`、`./internal/app` 中受影响的部分、`./internal/steward/...`；
  - 迁移的上下行；
  - 本地辅助、修正层、调度器、接口样本相关的集成用例，用 `ROOMUSIC_TEST_RUN` 收窄；
  - 合成数据覆盖：试填里出现过的每一类核对缺口、出自标签与出自路径的写入、人工修正跳过、外部值替换规则、撤销后恢复、拒绝率闸门、不等模型。
- C2：`npm run lint`、`npm run typecheck`，再跑改动组件与契约测试。

上线：
- 构建镜像，备份数据库，升级生产，迁移自动备份。
- 真机验收：
  - 修正层跑完首批；
  - 逐张对照真实目录，写入的值全部有本地出处，错写为 0；
  - まぼろし 的目录号从 CUE 文件名抄出后，改认确切版本；
  - 「周杰伦 (Jay Chou)」显示为「周杰伦」；
  - 识别不再等待；
  - 结果写入 `research/`。

## 合入顺序

1. T0 实现与测试通过 → 审阅 → 合入 main（已合入，9664eabc）。
2. L 实现与测试通过 → 审阅 → 合入 main，迁移 0110；主代理做 L 的前端部分（已合入，632263ae）。
3. R1 实现与测试通过 → 审阅 → 迁移顺延到 0111 起 → 合入 main，跑依赖门禁与改动包整包单测（已合入，86a3bf8c）。
4. R2 在 main 上实现，跑前端检查 → 提交（实际在 R1 分支上做，随后合入，f800e4f7）。
5. 构建镜像 → 备份数据库 → 升级生产（`.env` 版本号，`compose up -d --wait`）。
   - 已上线：先上 `local-f800e4f7`。发行队列在模型复核入口空转，修复合入 3ab8ebb2 后改上 `local-3ab8ebb2`。
6. 生产上执行：
   ```bash
   docker compose exec app /app/roomusic curation fill-trial --limit 50 --batch 8 --out <文件>
   ```
   主代理逐张对照真实目录，结果写入 `research/fill-trial-<日期>.md`。
7. 对照第 1 步的真机验收：放宽规则匹配逐张核对，错连为 0。
   - 已完成：11 张放宽规则匹配与 9 张新增匹配错连为 0，见 `research/step1-acceptance-2026-11-27.md`。
8. P1 实现、三轮返工、测试 → 合入 main（`15b881f8`）→ 上线 `local-2686c8e8`。
   - 真机验收两项未达成：声纹截断、组级不重查。见 `research/p1-acceptance-2026-11-27.md`。
9. P2 与两处补丁（规则 111）实现、测试四轮 → 合入 main（`97f62ef4`、`fce34556`）→ 上线 `local-28bc01fb`。
   - 真机验收：程序自己认到 Hounds of Love，错连为 0。见 `research/p2-acceptance-2026-11-27.md`。
10. P2b（规则 112）实现、修复、测试 → 合入 main（`efa38d10`）。
11. C1：实现、两轮返工、测试 → 合并 main 后跑整理相关 596 个 PostgreSQL 用例与整库 142 个样本 → 合入 main（`afc24393`）。
12. C2：前端 → 合入 main（`2c01fdc1`）→ 与 P2b 一起上线 `local-2c01fdc1`（迁移 0113）。
    - 真机验收：错写为 0；まぼろし 借 CUE 目录号认到确切版本；5 个范围因 `directory_id` 解析问题被搁置。见 `research/c1-acceptance-2026-11-27.md`。
13. C1b：`directory_id` 出处、逐字段容错、迁移 0114 放回搁置范围 → 测试 → 合入 main（`12e7bbe2`）→ 上线 `local-12e7bbe2`。
    - 真机验收：38 个范围全部完成，错写为 0。见 `research/c1-acceptance-2026-11-27.md`。

## 回退

- R1：回退合并提交并降回 `MatchRuleVersion`；生产用升级前的备份恢复。
- T0：命令只读，回退合并提交即可。
- L：回退合并提交；迁移 0110 有 down，恢复旧默认值与旧值。
