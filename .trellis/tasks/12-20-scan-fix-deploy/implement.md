# 执行计划

先读 ../12-20-scan-fixes/agent-guide.md 和 implement.jsonl 列出的规范。

## 顺序

1. R3 降权，含镜像内容。
2. R4 先监听，后端 main.go 加飞牛脚本。
3. 供应链：固定 SHA、secrets、binfmt、飞牛取镜像、dependabot。
4. D16 PG 镜像。
5. L6、L7、L8、L9、L10、L11、飞牛 set -u。

## 验证

实现代理：

- `bash -n`：所有改过的 shell 脚本，含 entrypoint、deploy/fnos/cmd/*、dev.sh、scripts/*.sh。
- `docker compose -f <文件> config -q`：所有改过的 Compose 文件。需要的变量用临时 env 文件提供。
- 后端：
  - `cd backend && mise exec -- go build ./... && mise exec -- go vet ./cmd/roomusic/`
  - 加依赖门禁。
- 工作流 YAML：用 `python3 -c 'import yaml,sys;[yaml.safe_load(open(f)) for f in sys.argv[1:]]' .github/workflows/*.yml .github/dependabot.yml` 检查。

测试代理：

- R4：给 serve 的启动包装写单元测试。启动阶段返回 503 与阶段值、存活端点为 200、切换后为正常处理；端口占用时立即失败。
- R3：构建生产镜像。
  - 镜像名用 `roomusic-scanfix-test:<随机>`，测完删除；构建用工作目录内容，不推送。
  - 以 `--user` 不设、`-e PUID=1000 -e PGID=1000 --security-opt no-new-privileges` 运行，bridge 网络加 `--sysctl net.ipv4.ip_unprivileged_port_start=1024`。
  - 只读核对：主进程 /proc/<pid>/status 的 CapAmb、CapEff，以及日志里 PTP 是否绑定成功。
  - 容器用唯一名字，测完删除。
  - 镜像构建很慢的话，可以只构建到运行层验证 entrypoint 与能力，在报告里说明。
- 飞牛脚本：用桩函数或临时目录跑 start、status 的等待逻辑，覆盖三种情况：存活即返回、进程退出报错、超时。
