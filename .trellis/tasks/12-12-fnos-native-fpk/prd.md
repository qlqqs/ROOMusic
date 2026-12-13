# 飞牛原生 fpk

## 目标

飞牛 fnOS 版 ROOMusic 改为原生应用包，不依赖 Docker：在飞牛“授权目录”里勾选的文件夹，不用重建、不用重启，就能在 ROOMusic 里选到并添加为音乐目录。

## 背景

- 2026-12-12 起多位用户反馈：飞牛 Docker 版授权目录后，添加音乐目录报“此路径不在允许的音乐目录中，或不是绝对路径。”根因是 `deploy/fnos/cmd/config_callback` 只运行 `render-compose` 重写 `docker-compose.yaml`，不重建容器（飞牛界面提示“编辑配置文件需重新构建才能生效”），容器里没有该目录，`backend/internal/library/roots.go:51` 的校验（目录须真实存在、不经符号链接，`backend/internal/library/scanner.go:920`）不通过。
- qlqq 决定不修补 Docker 版的重建流程，改做纯原生 fpk，沿用“fpk 内带 PG”的既定方向（记忆 embedded-postgres-over-sqlite）。
- v0.8.26（两容器）、v0.8.27（单容器）的签名 Docker 型 fpk 已附在 GitHub Release，已有用户在用；商店尚未送审。旧任务 `.trellis/tasks/12-08-fnos-fpk` 的规划、调研与 `store/` 材料在此基础上改写。
- 调研：`research/container-assumptions.md`（代码中的容器假设）、`research/fnos-native-and-pg-binaries.md`（飞牛原生规范、PG 可携带二进制）。要点：授权目录与共享目录对原生进程以 ACL 直接生效；上架包只能 `run-as=package`，不能 setcap、不能绑 1024 以下端口；生命周期脚本无 `PATH`、`HOME`；飞牛底座 Debian 12（glibc 2.36）；现有库由 Alpine（musl）PG 以 `en_US.utf8` 建立，换 glibc PG 后排序变化且不报警。

## 已定事项

| 事项 | 决定 | 来源 |
|---|---|---|
| 方向 | 纯原生 fpk，包内带 PG 18、ffmpeg、fpcalc、声音分析程序 | 12-12 qlqq |
| 分支 | 短期任务分支 `feat/fnos-native-fpk`（Orca 工作目录），真机验过后合入 main；Docker 型飞牛包在合入时整体替换，不并存 | 12-12 讨论 |
| Docker 版用户升级 | 自动升级、保留数据：停旧容器、数据库导出再导入、`/music` 路径改写为共享目录真实路径 | 12-12 选择框 |
| AirPlay 精确对时 | 商店包以应用用户运行，接受 HomePod、Sonos Era 无法投放；说明里写一条 SSH 开启一次系统设置的办法 | 12-12 选择框 |
| 文件夹选择框首层 | 只显示 ROOMusic 共享文件夹和已授权的文件夹（完整路径），授权后刷新即见；无权限提示改为去飞牛授权 | 12-12 选择框 |
| PG 二进制 | theseus-rs postgresql-binaries 18.x gnu 版，固定 sha256 并验证来源证明 | 主代理定，调研 B1 |
| 新库排序 | initdb 改为 builtin `C.UTF-8`，Docker 与原生新装共用；已有库不变 | 主代理定，按码位排序与旧 musl 库实际行为相同 |
| 程序文件来源 | 从同版本发布镜像取出，不在 fpk 流水线重编 | 主代理定，保证与镜像同一构建 |
| 包名与用户 | 沿用 `org.roomusic.app`、应用用户 `roomusic`，x86、arm 各一包；最低系统 1.2.1200 | 沿用 12-08 任务 |

## 需求

- R1 `deploy/fnos/` 为原生包：程序、PG、ffmpeg、fpcalc、roomusic-embed 放在安装目录，以应用用户运行；`cmd/main` 后台启动、就绪确认、停止、状态检查；失败原因写进 `TRIM_TEMP_LOGFILE`。（design §2、§3）
- R2 应用意外退出时自动重启，连续快速失败有上限；主进程被杀时不留下孤儿 PG。（design §3）
- R3 内置库 socket 目录可配置；数据根与密码文件上级目录自动创建；新库 builtin 排序；root 运行 CLI 时拒绝；报错与 CLI 文案不写死 `docker compose`。（design §4）
- R4 从 Docker 版升级自动迁移：v0.8.27 数据经导出导入进新库，`/music` 根目录改写为共享目录路径且标签写回设置不变，旧库原样保留；旧容器占端口时给出明确提示；v0.8.26 两容器库属主不对时提示先装 v0.8.27。（design §3、§5）
- R5 文件夹选择框首层只列共享文件夹与授权文件夹，授权变更后无需重启；飞牛下权限错误提示去授权。（design §6）
- R6 `scripts/build-fnos-fpk.sh` 产出原生 x86、arm 包并在 glibc 2.36 环境自检；`fnos.yml` 与 Release 发布沿用；去掉飞牛 compose 比对。（design §8）
- R7 文档写明原生安装、授权目录、从 Docker 版升级、旧库删除、PTP 手动开启办法；合同与 `store/` 材料更新。（design §7，implement 步骤 9）

## 验收标准

- A1 后端改动包单测与定向集成用例通过，覆盖 socket 目录、目录创建、builtin 新库、root 拒绝、浏览根文件。（R3、R5）
- A2 迁移用例：v0.8.27 镜像生成的合成库迁移后数据行数一致、根目录路径改写、标签写回设置不变、旧库保留；属主不对时不动数据并报错。（R4）
- A3 `test_fnos_package.py` 通过，覆盖环境导出、浏览根记录、就绪与失败、守护重启上限、停止清理、旧容器提示；actionlint 通过。（R1、R2、R4、R6）
- A4 本机 Debian 12 容器内以 uid 1000 演练：`--nosign` 包 start 后 `/readyz` 通过，登记共享目录与授权目录并扫描合成音频，授权列表变更后首层刷新即见，stop 后无残留进程；另演练一次从 v0.8.27 数据迁移。（R1、R2、R4、R5）
- A5 CI 通过，`fnos.yml` 不签名演练 x86、arm 成功。（R6）
- A6 文档、合同、`store/` 材料齐备。（R7）
- 真机项（qlqq，合入前）：安装、启动、桌面入口；授权后立即可选可添加；从 v0.8.27 Docker 版升级保留数据、旧容器被清掉或有提示；升级原生到原生保留数据；卸载行为；arm 设备；fnOS 是否自带 `en_US.utf8`、start/stop 超时、包用户能否操作 docker。

## 不做

- 商店包的 root 变体；修补 Docker 版的重建流程；v0.8.26 两容器库的直接迁移（需先装 v0.8.27）；自动删除迁移后的旧库；Docker 镜像与 Compose 部署的其他改动；自动上传商店。

## 规划决定

- 路线：人工选择；选择人 qlqq。
- 结果：2026-12-12 qlqq 批准最终规划摘要，含两处兼容取舍（v0.8.26 用户需先装 v0.8.27；Docker 新装 initdb 同样改用 builtin C.UTF-8）。
- 理由：三项产品决定由 qlqq 选择框拍板；技术选型依据 research/ 两份调研。
- 12-13 追加：卸载时加“删除数据库、设置和备份”单选，默认保留，共享文件夹音乐不删（qlqq 选择框确认）。

## 真机结果（12-12～12-13，本机飞牛测试机 fnOS 1.2.1202 x86，未签名包）

- 通过：v0.8.27 Docker 版升级（账号、目录编号、曲目保留，`/music` 改写为共享路径，重扫无变化，启用到运行约 15 秒，旧库与迁移导出保留，旧容器由飞牛删除）；授权后不重启即可选、登记、扫描，撤销即消失，只读生效；进程全属 roomusic，socket 在 `run/`，系统 PG15 仍占 5432；停止、启动各约 6 秒无残留、无崩溃恢复；`kill -9` 后 PG 1 秒内退出、5 秒后重启；原生到原生升级自动启动并保留数据与授权；v0.8.26 直接升级被拒并提示先装 v0.8.27；全新安装到运行约 18 秒；卸载向导保留/删除两种结果；读不了的子目录返回 `deployment: fnos` 提示；自带 `en_US.utf8`；应用用户无 docker 权限。
- 真机发现并修复：上层目录只给穿越权限导致所有目录判为不可写（`OpenMusicDirectory` 改 O_PATH 逐级查找）；`upgrade_init` 删旧容器没有权限（删除，旧容器由飞牛删）。
- 未验：签名包从 Docker 版升级后是否自动启动（未签名时停在“启用”，疑为信任从可信变未签名）；DLNA/AirPlay/Cast 与 HomePod（测试机网络无设备）；桌面图标新标签页；arm 设备。
