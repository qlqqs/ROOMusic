#!/usr/bin/env python3
"""用真实 Docker 串行验证生产部署。运行 sg docker -c 'python3 scripts/tests/test_production_deployment.py -v'。"""

import hashlib
import http.cookiejar
import json
import os
from pathlib import Path
import shutil
import socket
import subprocess
import tempfile
import time
import unittest
from urllib.error import HTTPError, URLError
from urllib.request import HTTPCookieProcessor, ProxyHandler, Request, build_opener, urlopen
import uuid
import wave

ROOT = Path(__file__).resolve().parents[2]
TEMP = ROOT / "temp"
MAIN_COMPOSE = ROOT / "compose.prod.yaml"
EXTERNAL_COMPOSE = ROOT / "deploy/production/compose.external-db.yaml"
NAS_COMPOSE = ROOT / "deploy/nas/compose.yaml"
FNOS_TEMPLATE = Path("deploy/fnos/app/docker/docker-compose.yaml.tpl")
FNOS_RELEASE = "0.8.26"
# 发布包内的模板与此提交中的模板相同，替换 @VERSION@ 后逐字节一致。
FNOS_RELEASE_TEMPLATE_COMMIT = "9587302e5f467011205d98f919bf960057fd425c"
ALPINE = "alpine:3.23@sha256:f3d55900449227ae9e237ede521e7b665d53a253b42065ba90b9db9275e198ad"
LEGACY_IMAGE = "ghcr.io/qlqqs/roomusic:0.8.0"
COMPOSE_VERSION = "v2.20.1"
COMPOSE_ASSET = "docker-compose-linux-x86_64"
COMPOSE_SHA256 = "804aa825c58b375901ba9dc9d0aa1648ce305d903a58f2a5c42bb5c6873b02bf"
DOCKER = ["docker", "--context", "default"]
ENV = {
    key: value
    for key, value in os.environ.items()
    if not key.startswith(("ROOMUSIC_", "COMPOSE_")) and key not in {"PUID", "PGID"}
}
ADMIN = {"username": "deployment-admin", "password": "synthetic-admin-password"}
STATE_DIRS = ("secrets", "data", "backups")
UP = ("up", "-d", "--wait", "--wait-timeout", "120")
BACKUPS = "/api/v1/system/backups"


def run(argv, *, cwd=ROOT, values=None, check=True, timeout=180, stdin=None):
    result = subprocess.run(
        argv, cwd=cwd, env={**ENV, **(values or {})}, input=stdin,
        text=True, capture_output=True, timeout=timeout,
    )
    if check and result.returncode:
        raise RuntimeError(
            f"{' '.join(argv[:4])} 退出码 {result.returncode}\n{result.stderr}\n{result.stdout}"
        )
    return result


def temporary_directory():
    TEMP.mkdir(exist_ok=True)
    return tempfile.TemporaryDirectory(prefix="roomusic-compose-test-", dir=TEMP)


def nas_compose(folder, music):
    return NAS_COMPOSE.read_text().replace("/path/to/roomusic", str(folder)).replace(
        "/path/to/music", str(music)
    )


def write_music_env(folder, music):
    (folder / ".env").write_text(f"ROOMUSIC_MUSIC_DIR={json.dumps(str(music), ensure_ascii=False)}\n")


def unused_ports():
    with socket.socket() as http_listener, socket.socket() as db_listener:
        http_listener.bind(("0.0.0.0", 0))
        db_listener.bind(("127.0.0.1", 0))
        return http_listener.getsockname()[1], db_listener.getsockname()[1]


class Deployment:
    def __init__(self, folder, music, image, identity):
        self.folder = folder
        self.music = music
        self.image = image
        self.identity = identity
        self.name = folder.parent.name
        self.extra = folder.parent / "resources.json"
        self.http_port, self.db_port = unused_ports()
        self.url = f"http://127.0.0.1:{self.http_port}"

    def configure(self, variant):
        repository, tag = self.image.rsplit(":", 1)
        self.env = {
            "ROOMUSIC_IMAGE": repository,
            "ROOMUSIC_VERSION": tag,
            "ROOMUSIC_APP_CONTAINER_NAME": f"{self.name}-app",
            "ROOMUSIC_HTTP_PORT": str(self.http_port),
        }
        if self.identity != (0, 0):
            self.set_identity(self.identity)
        override = {"app": {"cpus": 2, "mem_limit": "1g"}}
        if variant in ("legacy", "external"):
            self.env["ROOMUSIC_POSTGRES_CONTAINER_NAME"] = f"{self.name}-postgres"
            self.env["ROOMUSIC_DB_PORT"] = str(self.db_port)
            override["postgres"] = {"cpus": 1, "mem_limit": "512m"}
        if variant == "nas":
            compose = nas_compose(self.folder, self.music)
            compose = compose.replace("0.0.0.0:38988", f"0.0.0.0:{self.http_port}")
            override["app"].update(image=self.image, container_name=self.env["ROOMUSIC_APP_CONTAINER_NAME"])
        else:
            write_music_env(self.folder, self.music)
            if variant == "legacy":
                self.env["ROOMUSIC_VERSION"] = "0.8.0"
                compose = run(["git", "show", "v0.8.0:compose.prod.yaml"]).stdout
            elif variant == "external":
                compose = EXTERNAL_COMPOSE.read_text()
            else:
                compose = MAIN_COMPOSE.read_text()
        (self.folder / "compose.yaml").write_text(compose)
        self.extra.write_text(json.dumps({"services": override}))

    def configure_fnos(self, template, *, legacy=False):
        self.configure("main")
        appdest = self.folder.parent / "appdest"
        docker = appdest / "docker"
        docker.mkdir(parents=True, exist_ok=True)
        source = docker / "docker-compose.yaml.tpl"
        source.write_text(template.replace("@VERSION@", FNOS_RELEASE).replace(
            "127.0.0.1:55439", f"127.0.0.1:{self.db_port}"
        ), encoding="utf-8")
        uid, gid = self.identity
        run(["bash", str(ROOT / "deploy/fnos/cmd/render-compose")], values={
            "FNOS_COMPOSE_TEMPLATE": str(source),
            "FNOS_COMPOSE_OUTPUT": str(self.folder / "compose.yaml"),
            "TRIM_APPDEST": str(appdest),
            "TRIM_PKGVAR": str(self.folder),
            "TRIM_DATA_SHARE_PATHS": str(self.music),
            "TRIM_DATA_ACCESSIBLE_PATHS": "",
            "TRIM_SYS_TIMEZONE": "Etc/UTC",
            "TRIM_UID": str(uid),
            "TRIM_GID": str(gid),
        })
        override = json.loads(self.extra.read_text())
        override["services"]["app"].update(
            container_name=f"{self.name}-app",
            image=f"qlqqs/roomusic:{FNOS_RELEASE}" if legacy else self.image,
            environment={"ROOMUSIC_HTTP_ADDR": f"0.0.0.0:{self.http_port}"},
        )
        if legacy:
            override["services"]["postgres"] = {
                "container_name": f"{self.name}-postgres",
                "cpus": 1,
                "mem_limit": "512m",
            }
        self.extra.write_text(json.dumps(override))

    def set_identity(self, identity):
        self.identity = identity
        uid, gid = identity
        self.env.update(PUID=str(uid), PGID=str(gid))

    def compose(self, *args, check=True, stdin=None):
        return run(
            [*DOCKER, "compose", "-p", self.name, "-f", "compose.yaml", "-f", str(self.extra), *args],
            cwd=self.folder, values=self.env, check=check, stdin=stdin,
        )

    def helper(self, script, *args):
        return run([
            *DOCKER, "run", "--rm", "--name", f"{self.name}-helper",
            "--network", "none", "--user", "0:0", "--cpus", "0.5", "--memory", "128m",
            "--mount", f"type=bind,src={self.folder},dst=/work", "--workdir", "/work",
            ALPINE, "sh", "-ec", script, "deployment-test", *args,
        ]).stdout.strip()

    def down(self):
        self.compose("down", "--remove-orphans", "--volumes")

    def cleanup(self):
        if (self.folder / "compose.yaml").is_file():
            self.down()
            # 换成单服务配置后，down 会移除孤立容器，但旧配置声明的网络要单独删除。
            networks = run([
                *DOCKER, "network", "ls", "--quiet",
                "--filter", f"label=com.docker.compose.project={self.name}",
            ]).stdout.split()
            if networks:
                run([*DOCKER, "network", "rm", *networks])
        if any((self.folder / name).exists() for name in (*STATE_DIRS, "postgres")):
            self.helper('rm -rf -- "$@"', *STATE_DIRS, "postgres")

    def up(self):
        result = self.compose(*UP, "app", check=False)
        if result.returncode:
            logs = self.compose("logs", "--no-color", "--tail", "40", check=False)
            raise AssertionError(f"Compose 启动失败\n{result.stderr}\n{logs.stdout}")
        self.request("/readyz")

    def wait_until(self, description, condition, timeout=120):
        deadline = time.monotonic() + timeout
        last_error = None
        while time.monotonic() < deadline:
            try:
                result = condition()
                if result:
                    return result
            except (ConnectionError, TimeoutError, URLError) as error:
                last_error = error
            time.sleep(0.5)
        logs = self.compose("logs", "--no-color", "--tail", "40", "app", check=False)
        raise AssertionError(f"{description}超时（{last_error}）\n{logs.stdout}")

    def wait_ready(self):
        self.wait_until(
            "等待应用就绪",
            lambda: self.request("/readyz", status=(200, 503))["status"] == "ready",
        )

    def request(self, path, status=200, *, body=None, session=None, idempotency_key=None, method=None):
        headers = {"Origin": self.url}
        if body is not None:
            headers["Content-Type"] = "application/json"
        if idempotency_key is not None:
            headers["Idempotency-Key"] = idempotency_key
        data = None if body is None else json.dumps(body).encode()
        opener = session or build_opener(ProxyHandler({}))
        try:
            response = opener.open(Request(self.url + path, data, headers, method=method), timeout=10)
        except HTTPError as error:
            response = error
        with response:
            expected = status if isinstance(status, tuple) else (status,)
            if response.status not in expected:
                raise AssertionError(f"{path} 返回 HTTP {response.status}，预期 {status}")
            if response.headers.get_content_type() == "application/json":
                return json.load(response)

    def login(self):
        session = build_opener(ProxyHandler({}), HTTPCookieProcessor(http.cookiejar.CookieJar()))
        user = self.request("/api/v1/auth/login", body=ADMIN, session=session)
        return session, user

    def password_digest(self):
        return self.helper("sha256sum secrets/postgres_password | cut -d ' ' -f 1")

    def app_restart_count(self):
        container = self.compose("ps", "-a", "-q", "app").stdout.strip()
        return int(run([*DOCKER, "inspect", "--format", "{{.RestartCount}}", container]).stdout)


class ProductionDeploymentTests(unittest.TestCase):
    @classmethod
    def setUpClass(cls):
        if run([*DOCKER, "image", "inspect", ALPINE], check=False).returncode:
            run([*DOCKER, "pull", ALPINE])
            cls.addClassCleanup(run, [*DOCKER, "image", "rm", ALPINE])
        cls.image = f"roomusic-compose-test:{uuid.uuid4().hex}"
        run(
            [*DOCKER, "build", "-f", "deploy/production/Dockerfile", "-t", cls.image, "."],
            timeout=1200,
        )
        cls.addClassCleanup(run, [*DOCKER, "image", "rm", cls.image])

    def deployment(self, variant="main", identity=(0, 0)):
        temporary = temporary_directory()
        self.addCleanup(temporary.cleanup)
        work = Path(temporary.name)
        folder = work / "deployment"
        music = work / "music"
        folder.mkdir(mode=0o755)
        music.mkdir(mode=0o755)
        deployment = Deployment(folder, music, self.image, identity)
        self.addCleanup(deployment.cleanup)
        deployment.configure(variant)
        return deployment

    def test_fresh_install_setup_and_scan(self):
        deployment = self.deployment()
        self.assertEqual({p.name for p in deployment.folder.iterdir()}, {"compose.yaml", ".env"})
        track = deployment.music / "synthetic.wav"
        with wave.open(str(track), "wb") as audio:
            audio.setparams((1, 2, 44100, 0, "NONE", "not compressed"))
            audio.writeframes(b"\x00\x00" * 44100)
        written = time.time() - 180
        os.utime(track, (written, written))
        deployment.up()
        deployment.helper("grep -Exq '[0-9a-f]{64}' secrets/postgres_password")
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        self.assertEqual((admin["username"], admin["role"]), (ADMIN["username"], "admin"))
        session, user = deployment.login()
        self.assertEqual(user, admin)
        deployment.request(
            "/api/v1/library-roots", 201, body={"path": "/music"}, session=session,
            idempotency_key="deployment-music-root",
        )
        scan = deployment.request(
            "/api/v1/scans", 202, body={}, session=session,
            idempotency_key="deployment-scan",
        )
        deadline = time.monotonic() + 60
        while scan["finished_at"] is None and time.monotonic() < deadline:
            time.sleep(0.5)
            scan = deployment.request(f"/api/v1/scans/{scan['id']}", session=session)
        self.assertEqual(scan["status"], "succeeded", scan)
        self.assertEqual(scan["progress"]["files_processed"], 1)
        self.assertEqual(scan["skipped_files"], 0)

        deployment.compose("restart", "app")
        deployment.wait_ready()
        session, user = deployment.login()
        self.assertEqual(user, admin)
        persisted = deployment.request(f"/api/v1/scans/{scan['id']}", session=session)
        self.assertEqual(persisted["status"], "succeeded")
        self.assertEqual(persisted["progress"]["files_processed"], 1)

    def test_embedded_install_restart_puid_1000(self):
        deployment = self.deployment(identity=(1000, 1000))
        deployment.up()
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        deployment.compose("restart", "app")
        deployment.wait_ready()
        self.assertEqual(deployment.login()[1], admin)
        self.assertEqual(
            deployment.compose("exec", "-T", "app", "awk", "/^Uid:/{print $2}", "/proc/1/status").stdout.strip(),
            "1000",
        )

    def test_embedded_adopts_external_database(self):
        for identity in ((0, 0), (1000, 1000)):
            with self.subTest(identity=identity):
                deployment = self.deployment("external", identity)
                deployment.up()
                admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
                password_digest = deployment.password_digest()
                deployment.helper("test -s postgres/18/docker/PG_VERSION")

                deployment.down()
                deployment.configure("main")
                deployment.up()
                self.assertEqual(deployment.login()[1], admin)
                deployment.helper("test -s postgres/18/roomusic/PG_VERSION && test ! -e postgres/18/docker")
                self.assertTrue(deployment.password_digest() == password_digest, "接管修改了密码文件")

                deployment.compose("stop", "app")
                deployment.configure("external")
                deployment.compose(*UP, "postgres")
                self.assertEqual(
                    deployment.compose(
                        "exec", "-T", "postgres", "psql", "-U", "roomusic", "-d", "roomusic", "-At",
                        "-c", "SELECT to_regclass('public.schema_migrations') IS NULL",
                    ).stdout.strip(),
                    "t",
                )
                deployment.down()
                deployment.configure("main")
                deployment.up()
                self.assertEqual(deployment.login()[1], admin)
                self.assertTrue(deployment.password_digest() == password_digest, "重启旧库修改了密码文件")
                deployment.down()

    def test_embedded_adopts_fnos_0_8_26_database(self):
        source = run(["git", "show", f"v{FNOS_RELEASE}:{FNOS_TEMPLATE}"], check=False)
        if source.returncode:
            # v0.8.26 标签早于飞牛源码入库，发布包使用同一版本镜像和此模板。
            source = run(["git", "show", f"{FNOS_RELEASE_TEMPLATE_COMMIT}:{FNOS_TEMPLATE}"])
        image = f"qlqqs/roomusic:{FNOS_RELEASE}"
        if run([*DOCKER, "image", "inspect", image], check=False).returncode:
            run([*DOCKER, "pull", image])
            self.addCleanup(run, [*DOCKER, "image", "rm", image])
        deployment = self.deployment(identity=(1000, 1000))
        deployment.configure_fnos(source.stdout, legacy=True)
        deployment.up()
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        deployment.down()
        deployment.configure_fnos((ROOT / FNOS_TEMPLATE).read_text())
        deployment.up()
        self.assertEqual(deployment.login()[1], {**admin, "locale": admin.get("locale")})
        deployment.helper("test -s postgres/18/roomusic/PG_VERSION && test ! -e postgres/18/docker")

    def test_embedded_refuses_running_external_database(self):
        for identity in ((0, 0), (1000, 1000)):
            with self.subTest(identity=identity):
                deployment = self.deployment("external", identity)
                deployment.up()
                admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
                probe = (
                    "test ! -e postgres/18/roomusic; "
                    "stat -c '%i %u:%g %a' postgres/18/docker postgres/18/docker/PG_VERSION; "
                    "sha256sum postgres/18/docker/PG_VERSION postgres/18/docker/postmaster.pid"
                )
                before = deployment.helper(probe)
                deployment.configure("main")
                result = deployment.compose(*UP, "app", check=False)
                self.assertNotEqual(result.returncode, 0, "旧数据库仍运行时应用启动成功")
                logs = deployment.compose("logs", "--no-color", "app").stdout
                self.assertIn("数据库目录正被旧的 postgres 容器使用", logs)
                self.assertEqual(deployment.helper(probe), before)
                deployment.configure("external")
                deployment.up()
                self.assertEqual(deployment.login()[1], admin)
                deployment.down()

    def test_embedded_backup_exec_and_run_lock(self):
        deployment = self.deployment()
        deployment.up()
        result = deployment.compose("run", "--rm", "-T", "app", "backup", check=False)
        self.assertNotEqual(result.returncode, 0, "应用运行时另一个容器成功执行了备份")
        self.assertIn("先停止应用", result.stderr + result.stdout)
        result = deployment.compose("exec", "-T", "app", "/app/roomusic", "backup")
        self.assertIn("已备份：", result.stdout)
        deployment.helper('set -- backups/*-manual.dump; test "$#" -eq 1 && test -s "$1"')

    def test_embedded_cli_restore_while_stopped(self):
        deployment = self.deployment()
        deployment.up()
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        deployment.compose("stop", "app")
        deployment.compose("run", "--rm", "-T", "app", "backup")
        backup = deployment.helper('set -- backups/*-manual.dump; test "$#" -eq 1; basename "$1"')
        deployment.up()
        self.add_backup_restore_probe(deployment)

        deployment.compose("stop", "app")
        result = deployment.compose("run", "--rm", "-T", "app", "restore", backup, stdin="roomusic\n")
        self.assertIn("已恢复", result.stdout)
        deployment.up()
        self.assert_backup_restore_probe_removed(deployment, admin)

    def test_embedded_web_restore_restarts_app(self):
        deployment = self.deployment()
        deployment.up()
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        session, _ = deployment.login()
        deployment.request(BACKUPS, 202, session=session, method="POST")

        def manual_backup():
            overview = deployment.request(BACKUPS, session=session)
            return next((backup for backup in overview["backups"] if backup["source"] == "manual"), None)

        backup = deployment.wait_until("等待网页备份完成", manual_backup)
        self.add_backup_restore_probe(deployment)
        target = f"{BACKUPS}/{backup['name']}/restore"
        deployment.request(target, session=session)

        def server_start_count():
            logs = deployment.compose("logs", "--no-color", "app").stdout
            return logs.count('"event":"platform.server.starting"')

        starts = server_start_count()
        deployment.request(target, 202, session=session, method="POST")
        deployment.wait_until("等待应用自动重启并恢复备份", lambda: server_start_count() > starts)
        deployment.wait_ready()

        self.assert_backup_restore_probe_removed(deployment, admin)
        session, _ = deployment.login()
        restore = deployment.request(BACKUPS, session=session)["last_restore"]
        self.assertEqual((restore["name"], restore["result"]), (backup["name"], "restored"))
        self.assertTrue(restore["safety_backup"])

    def add_backup_restore_probe(self, deployment):
        session, _ = deployment.login()
        deployment.request("/api/v1/library-roots", 201, body={"path": "/music"}, session=session,
                           idempotency_key="add-root-after-backup")
        self.assertEqual(len(deployment.request("/api/v1/library-roots", session=session)["items"]), 1)

    def assert_backup_restore_probe_removed(self, deployment, admin):
        session, user = deployment.login()
        self.assertEqual(user, admin)
        self.assertEqual(deployment.request("/api/v1/library-roots", session=session)["items"], [])

    def test_embedded_postgres_shutdown_and_crash_recovery(self):
        deployment = self.deployment()
        deployment.up()
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        deployment.helper("test -s postgres/18/roomusic/postmaster.pid")
        deployment.compose("stop", "app")
        deployment.helper("test ! -e postgres/18/roomusic/postmaster.pid")

        deployment.up()
        restart_count = deployment.app_restart_count()
        deployment.compose(
            "exec", "-T", "app", "sh", "-ec",
            'read -r pid < /var/lib/postgresql/18/roomusic/postmaster.pid; kill -9 "$pid"',
        )
        self.wait_for_app_restart(deployment, restart_count)
        self.assertEqual(deployment.login()[1], admin)

    def wait_for_app_restart(self, deployment, restart_count):
        deployment.wait_until(
            "等待 Docker 自动重启应用",
            lambda: deployment.app_restart_count() > restart_count,
        )
        deployment.wait_ready()

    def test_down_up_reuses_password(self):
        deployment = self.deployment()
        deployment.up()
        password_digest = deployment.password_digest()
        deployment.down()
        deployment.up()
        self.assertTrue(deployment.password_digest() == password_digest, "密码文件内容已变化")

    def test_existing_database_without_password_is_rejected(self):
        deployment = self.deployment()
        deployment.up()
        deployment.down()
        deployment.helper("test -s postgres/18/roomusic/PG_VERSION && rm secrets/postgres_password")
        result = deployment.compose(*UP, "app", check=False)
        self.assertNotEqual(result.returncode, 0, "缺少密码文件时应用启动成功")
        logs = deployment.compose("logs", "--no-color", "app").stdout
        self.assertIn("缺少密码文件", logs)
        container = deployment.compose("ps", "-a", "-q", "app").stdout.strip()
        exit_code = run([*DOCKER, "inspect", "--format", "{{.State.ExitCode}}", container]).stdout
        self.assertEqual(exit_code.strip(), "1")
        deployment.helper("test -s postgres/18/roomusic/PG_VERSION && test ! -e secrets/postgres_password")

    def assert_writable(self, deployment):
        uid, gid = deployment.identity
        expected = f"{uid}:{gid}"
        self.assertEqual(
            deployment.helper("stat -c '%u:%g:%a' secrets data backups secrets/postgres_password").splitlines(),
            [f"{expected}:700"] * 3 + [f"{expected}:600"],
        )
        deployment.compose(
            "exec", "-T", "--user", expected, "app", "sh", "-ec",
            'grep -Eq "^Uid:[[:space:]]+$1[[:space:]]" /proc/1/status; '
            'grep -Eq "^Gid:[[:space:]]+$2[[:space:]]" /proc/1/status; '
            'printf write-probe > /data/write-probe',
            "app-test", str(uid), str(gid),
        )
        deployment.compose("stop", "app")
        deployment.compose("run", "--rm", "-T", "app", "backup")
        deployment.helper(
            'test -s data/write-probe; set -- backups/*-manual.dump; test -s "$1"'
        )

    def check_nas_owner(self, uid, gid):
        deployment = self.deployment(identity=(uid, gid))
        deployment.helper(
            'mkdir -m 0700 secrets data backups; touch data/nas-owner-probe; '
            'chown "$1" secrets data backups',
            f"{uid}:{gid}",
        )
        deployment.up()
        self.assert_writable(deployment)
        self.assertEqual(deployment.helper("stat -c '%u:%g' data/nas-owner-probe"), f"{uid}:{gid}")

    def test_nas_owner_synology_1026_100(self):
        self.check_nas_owner(1026, 100)

    def test_nas_owner_1000_10(self):
        self.check_nas_owner(1000, 10)

    def test_nas_owner_unraid_99_100(self):
        self.check_nas_owner(99, 100)

    def test_nas_owner_truenas_568_568(self):
        self.check_nas_owner(568, 568)

    def test_docker_created_directories_change_owner(self):
        deployment = self.deployment(identity=(1026, 100))
        self.assertFalse(any((deployment.folder / name).exists() for name in STATE_DIRS))
        deployment.up()
        self.assert_writable(deployment)

    def test_change_puid_reassigns_deployment_ownership(self):
        deployment = self.deployment(identity=(1026, 100))
        deployment.up()
        self.assert_writable(deployment)

        deployment.down()
        deployment.set_identity((1028, 100))
        deployment.up()
        self.assert_writable(deployment)

    def test_puid_keeps_bind_capability_under_no_new_privileges(self):
        # host 网络下宿主默认只允许特权进程绑定 1024 以下端口。改用 bridge 网络加同样的 sysctl 模拟，
        # 不在宿主上占用 319/320；其余能力与 no-new-privileges 沿用主 Compose 文件。
        deployment = self.deployment(identity=(1000, 1000))
        override = json.loads(deployment.extra.read_text())
        override["services"]["app"].update(
            network_mode="bridge", sysctls={"net.ipv4.ip_unprivileged_port_start": "1024"},
        )
        deployment.extra.write_text(json.dumps(override))
        deployment.compose(*UP, "app")

        def app_shell(script):
            return deployment.compose("exec", "-T", "app", "sh", "-ec", script).stdout
        self.assertEqual(app_shell("cat /proc/sys/net/ipv4/ip_unprivileged_port_start").strip(), "1024")
        status = dict(
            line.split(":", 1) for line in app_shell("cat /proc/1/status").splitlines() if ":" in line
        )
        net_bind_service = 1 << 10
        self.assertEqual(status["Uid"].split()[0], "1000")
        self.assertEqual(status["NoNewPrivs"].strip(), "1")
        for field in ("CapEff", "CapAmb"):
            with self.subTest(field=field):
                self.assertTrue(int(status[field], 16) & net_bind_service, f"{field}={status[field].strip()}")

        def ptp_result():
            logs = deployment.compose("logs", "--no-color", "app").stdout
            return next((event for event in ('"event":"ptp.ready"', '"event":"ptp.unavailable"') if event in logs), None)
        self.assertEqual(deployment.wait_until("等待 PTP 时钟端口", ptp_result), '"event":"ptp.ready"')

    def test_entrypoint_owner_mark_limits_data_rescan(self):
        deployment = self.deployment()
        identity = "1026:100"

        def entrypoint(puid, pgid):
            result = run([
                *DOCKER, "run", "--rm", "--name", f"{deployment.name}-entrypoint", "--network", "none",
                "--user", "0:0", "-e", f"PUID={puid}", "-e", f"PGID={pgid}",
                # 外部数据库地址只用来跳过内置库目录处理，version 不会连接它。
                "-e", "ROOMUSIC_DATABASE_URL=postgres://synthetic@127.0.0.1:1/synthetic",
                "--mount", f"type=bind,src={deployment.folder / 'secrets'},dst=/run/secrets",
                "--mount", f"type=bind,src={deployment.folder / 'data'},dst=/data",
                "--mount", f"type=bind,src={deployment.folder / 'backups'},dst=/backups",
                self.image, "version",
            ])
            self.assertTrue(result.stdout.startswith("roomusic "), result.stdout)

        def owners(*paths):
            return deployment.helper('stat -c "%n %u:%g" "$@"', *paths).splitlines()

        def mark():
            return deployment.helper("cat data/.roomusic-owner 2>/dev/null || echo 无记录")

        deployment.helper("mkdir -m 0700 secrets data backups; touch data/old backups/old")
        entrypoint(1026, 100)
        self.assertEqual(owners("data/old", "backups/old"), [f"data/old {identity}", f"backups/old {identity}"])
        self.assertEqual(mark(), identity)

        # 同一身份再次启动：data 不再逐个检查，backups 每次都改回。
        deployment.helper("touch data/new backups/new")
        entrypoint(1026, 100)
        self.assertEqual(owners("data/new", "backups/new"), ["data/new 0:0", f"backups/new {identity}"])

        entrypoint(0, 0)
        self.assertEqual(mark(), "无记录")

        entrypoint(1026, 100)
        self.assertEqual(owners("data/new"), [f"data/new {identity}"])
        self.assertEqual(mark(), identity)

    def test_single_file_without_env(self):
        deployment = self.deployment("nas")
        self.assertEqual({p.name for p in deployment.folder.iterdir()}, {"compose.yaml"})
        deployment.up()
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        self.assertEqual((admin["username"], admin["role"]), (ADMIN["username"], "admin"))

    def test_upgrade_from_0_8_0(self):
        if run([*DOCKER, "image", "inspect", LEGACY_IMAGE], check=False).returncode:
            try:
                pull = run([*DOCKER, "pull", LEGACY_IMAGE], check=False)
            except subprocess.TimeoutExpired:
                self.skipTest(f"拉取 {LEGACY_IMAGE} 超时")
            if pull.returncode:
                self.skipTest(f"无法拉取 {LEGACY_IMAGE}：{pull.stderr.strip()}")
            self.addCleanup(run, [*DOCKER, "image", "rm", LEGACY_IMAGE])
        deployment = self.deployment("legacy")
        # 复现旧安装脚本的目录、属主和权限，交给官方 PostgreSQL 入口初始化。
        deployment.helper(
            "umask 077; mkdir secrets data backups; mkdir -m 0755 postgres; "
            "od -An -v -N32 -tx1 /dev/urandom | tr -d ' \\n' > secrets/postgres_password; "
            "chown 1000:1000 secrets secrets/postgres_password data backups"
        )
        deployment.up()
        admin = deployment.request("/api/v1/setup/admin", 201, body=ADMIN)
        password_digest = deployment.password_digest()
        deployment.configure("external")
        deployment.up()
        self.assertTrue(deployment.password_digest() == password_digest, "升级修改了密码文件")
        session, user = deployment.login()
        self.assertEqual(user, {**admin, "locale": None})
        self.assertEqual(deployment.request("/api/v1/auth/me", session=session), user)


class ComposeCompatibilityTests(unittest.TestCase):
    def test_compose_v2_20_1(self):
        with temporary_directory() as temporary:
            work = Path(temporary)
            binary = work / COMPOSE_ASSET
            release_url = f"https://github.com/docker/compose/releases/download/{COMPOSE_VERSION}/{COMPOSE_ASSET}"
            with urlopen(release_url, timeout=60) as response, binary.open("wb") as target:
                shutil.copyfileobj(response, target)
            with binary.open("rb") as downloaded:
                checksum = hashlib.file_digest(downloaded, "sha256").hexdigest()
            self.assertEqual(checksum, COMPOSE_SHA256)
            binary.chmod(0o700)
            version = run([str(binary), "version", "--short"], cwd=work).stdout.strip()
            self.assertEqual(version.removeprefix("v"), COMPOSE_VERSION.removeprefix("v"))

            music = work / "music"
            music.mkdir()
            for variant in ("main", "external", "nas"):
                with self.subTest(variant=variant):
                    folder = work / variant
                    folder.mkdir()
                    if variant != "nas":
                        write_music_env(folder, music)
                        compose = (MAIN_COMPOSE if variant == "main" else EXTERNAL_COMPOSE).read_text()
                    else:
                        compose = nas_compose(folder, music)
                    (folder / "compose.yaml").write_text(compose)
                    run([str(binary), "-f", "compose.yaml", "config", "--quiet"], cwd=folder)


if __name__ == "__main__":
    unittest.main()
