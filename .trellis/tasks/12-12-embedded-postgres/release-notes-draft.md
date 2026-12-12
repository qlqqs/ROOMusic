# 发版时并入下一版 docs/releases/v<版本>.md 的内容

（这一版的更新说明文件可能由别的会话同时编写，这里只放本任务要加的条目，发版时合并。）

## ⚠️ 升级注意

- **新安装只有一个容器，数据库内置在里面。** 已有的应用和数据库两个容器的部署不用改动，照常 `docker compose pull && docker compose up -d --wait`；以后取部署文件请下载 `deploy/production/compose.external-db.yaml`，不要换成新的 `compose.prod.yaml`。想换成单容器：先 `docker compose down`，再换 Compose 文件后启动，原来的数据库和密码自动接管，不用备份恢复。步骤和退回方法见部署说明的“两容器部署”一节。
- **飞牛安装包改为单容器。** 从 v0.8.26 升级时自动接管原来的数据库，不用做任何操作。
- **备份、重置密码用 `docker compose exec`。** 单容器下应用运行时，`docker compose run --rm app ...` 拿不到数据库，会提示先停止应用；命令行恢复仍是先 `stop` 再 `run --rm`。

## 新功能

- **不用单独安装数据库。** PostgreSQL 内置在应用容器里，由应用启动和停止，只在容器内部通信，不占端口。

---

## ⚠️ Upgrade notes

- **New installs run in a single container with the database built in.** Existing deployments with separate app and database containers need no changes and upgrade as usual with `docker compose pull && docker compose up -d --wait`; when you fetch deployment files later, download `deploy/production/compose.external-db.yaml` rather than the new `compose.prod.yaml`. To switch to a single container, run `docker compose down` first, then swap the Compose file and start; the existing database and password are taken over automatically, with no backup or restore. Steps and how to switch back are under "两容器部署" in the deployment guide.
- **The fnOS package is now a single container.** Upgrading from v0.8.26 takes over the existing database automatically; nothing to do.
- **Use `docker compose exec` for backups and password resets.** With the single container, `docker compose run --rm app ...` can't reach the database while the app is running and asks you to stop the app first; command-line restore is still `stop` then `run --rm`.

## New features

- **No separate database to install.** PostgreSQL is built into the app container, started and stopped by the app, and only reachable inside the container.

---

# 上架单容器版 fpk 时同步

`.trellis/tasks/12-08-fnos-fpk/store/listing.md` 的“审核说明”前两条与网络一条改为：

- 应用只有一个容器，PostgreSQL 数据库内置在应用镜像里，镜像已随安装包附带（x86 与 arm 各一个安装包）。
- 应用以飞牛应用用户运行，不以 root 长期运行。容器的入口脚本启动时以 root 修正数据目录属主，随后应用和数据库都降到应用用户运行。
- 使用 host 网络：DLNA、AirPlay、Google Cast 设备发现依赖局域网组播；AirPlay 2 多房间同步需要 UDP 319/320 精确对时端口。网页端口 38988；数据库只在容器内部通信，不占端口。
