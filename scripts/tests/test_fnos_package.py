#!/usr/bin/env python3
"""用合成数据验证飞牛原生包的生命周期与打包准备。"""

import errno
import json
import os
from pathlib import Path
import shutil
import signal
import socket
import subprocess
import sys
import tempfile
import time
import unittest


ROOT = Path(__file__).resolve().parents[2]
DEPLOY = ROOT / "deploy/fnos"
BUILD = ROOT / "scripts/build-fnos-fpk.sh"
VERSION = "1.2.3"
PORT = 38988

FAKE_ROOMUSIC = r'''
from http.server import BaseHTTPRequestHandler, HTTPServer
import json
import os
from pathlib import Path
import signal
import subprocess
import sys

state = Path(os.environ["TRIM_PKGVAR"])
args = sys.argv[1:]
calls = state / "roomusic-calls"
with calls.open("a", encoding="utf-8") as output:
    output.write(json.dumps({
        "args": args, "locpath": os.environ.get("LOCPATH"), "pid": os.getpid(),
    }) + "\n")

if args:
    if args[0] != "migrate-legacy-db":
        sys.exit(99)
    print("合成数据库迁移日志", file=sys.stderr)
    sys.exit(int(os.environ.get("FNOS_TEST_MIGRATION_EXIT", "0")))

mode = os.environ.get("FNOS_TEST_MODE", "ready")
attempt = len(calls.read_text(encoding="utf-8").splitlines())
if mode == "fail" or (mode == "retry" and attempt == 1):
    print(f"合成启动错误，第 {attempt} 次", file=sys.stderr)
    sys.exit(11)
if mode == "retry":
    sys.exit(0)

worker = None
if mode in ("graceful-group", "orphan-group", "stubborn-group"):
    worker = subprocess.Popen(
        [sys.executable, "-c", "import signal; signal.pause()"],
        stdin=subprocess.DEVNULL, stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL,
    )
    (state / "worker.pid").write_text(str(worker.pid), encoding="utf-8")


def terminate(signum, frame):
    (state / "received-term").touch()
    if mode == "stubborn-group":
        return
    if mode == "graceful-group":
        worker.terminate()
        worker.wait()
    sys.exit(0)


signal.signal(signal.SIGTERM, terminate)
if mode == "wait":
    (state / "child-ready").touch()
    signal.pause()
    sys.exit(0)


class Handler(BaseHTTPRequestHandler):
    # 模拟大库升级：存活端点可用，就绪端点在迁移完成前一直是 503。
    def do_GET(self):
        if self.path == "/readyz":
            self.send_error(503)
        elif self.path != "/healthz":
            self.send_error(404)
        elif (state / "not-live").exists():
            self.send_error(503)
        else:
            self.send_response(200)
            self.end_headers()

    def log_message(self, *args):
        pass


port = int(os.environ["ROOMUSIC_HTTP_ADDR"].rsplit(":", 1)[1])
with HTTPServer(("127.0.0.1", port), Handler) as server:
    server.serve_forever()
'''


class FnosPackageTestCase(unittest.TestCase):
    def setUp(self):
        temp = ROOT / "temp"
        temp.mkdir(exist_ok=True)
        fixture = tempfile.TemporaryDirectory(prefix="fnos-test-", dir=temp)
        self.addCleanup(fixture.cleanup)
        self.folder = Path(fixture.name)
        self.env = {"PATH": os.defpath}

    def run_command(self, *args, env=None):
        return subprocess.run(
            args, cwd=self.folder, env=self.env if env is None else env,
            text=True, capture_output=True, timeout=20,
        )

    def assert_exit_code(self, result, code):
        self.assertEqual(result.returncode, code, result.stdout + result.stderr)


class FnosLifecycleTestCase(FnosPackageTestCase):
    def setUp(self):
        super().setUp()
        self.pkgvar = self.folder / "pkgvar"
        self.app = self.folder / "app"
        self.home = self.folder / "home"
        self.share = "/volume-test/ROOMusic 共享"
        self.pkgvar.mkdir()
        self.temp_log = self.folder / "trim.log"
        self.browse_roots = self.pkgvar / "browse_roots"
        self.trim = {
            "TRIM_APPDEST": str(self.app),
            "TRIM_PKGHOME": str(self.home),
            "TRIM_PKGVAR": str(self.pkgvar),
            "TRIM_DATA_SHARE_PATHS": self.share,
            "TRIM_SYS_TIMEZONE": "Asia/Shanghai",
            "TRIM_TEMP_LOGFILE": str(self.temp_log),
        }
        self.env.update(self.trim)


class CommonEnvironmentTests(FnosLifecycleTestCase):
    def test_exports_environment_without_inherited_path_or_home(self):
        result = self.run_command(
            "env", "-i", *(f"{key}={value}" for key, value in self.trim.items()),
            "/bin/bash", "-c", 'source "$1"\nenv -0', "bash", DEPLOY / "cmd/common",
        )
        self.assert_exit_code(result, 0)
        exported = dict(item.split("=", 1) for item in result.stdout.split("\0") if item)
        actual = {
            key: value for key, value in exported.items()
            if key in ("PATH", "HOME") or key.startswith("ROOMUSIC_")
        }
        expected = {
            "PATH": "/usr/local/sbin:/usr/local/bin:/usr/sbin:/usr/bin:/sbin:/bin",
            "HOME": str(self.home),
            "ROOMUSIC_ENV": "production",
            "ROOMUSIC_HTTP_ADDR": f"0.0.0.0:{PORT}",
            "ROOMUSIC_DATA_DIR": str(self.pkgvar / "data"),
            "ROOMUSIC_BACKUP_DIR": str(self.pkgvar / "backups"),
            "ROOMUSIC_DB_PASSWORD_FILE": str(self.pkgvar / "secrets/postgres_password"),
            "ROOMUSIC_PG_DATA_ROOT": str(self.pkgvar / "pgdata"),
            "ROOMUSIC_PG_SOCKET_DIR": str(self.pkgvar / "run"),
            "ROOMUSIC_PG_BIN_DIR": str(self.app / "pgsql/bin"),
            "ROOMUSIC_PG_HBA_FILE": str(self.app / "postgres/pg_hba.conf"),
            "ROOMUSIC_FFMPEG_PATH": str(self.app / "bin/ffmpeg"),
            "ROOMUSIC_FPCALC_PATH": str(self.app / "bin/fpcalc"),
            "ROOMUSIC_EMBED_PATH": str(self.app / "bin/roomusic-embed"),
            "ROOMUSIC_BROWSE_ROOTS_FILE": str(self.browse_roots),
            "ROOMUSIC_DEPLOY_DIR": str(self.app),
            "ROOMUSIC_UPDATE_CHECK_DISABLED": "true",
            "ROOMUSIC_TIMEZONE": self.trim["TRIM_SYS_TIMEZONE"],
            "ROOMUSIC_PG_SHARED_BUFFERS": "512MB",
            "ROOMUSIC_PG_WORK_MEM": "16MB",
            "ROOMUSIC_PG_MAINTENANCE_WORK_MEM": "256MB",
            "ROOMUSIC_PG_MAX_WAL_SIZE": "2GB",
            "ROOMUSIC_SCAN_WORKERS": "4",
            "ROOMUSIC_AUDIO_ANALYSIS_WORKERS": "1",
            "ROOMUSIC_SONIC_ANALYSIS": "on",
            "ROOMUSIC_BACKUP_HOUR": "3",
            "ROOMUSIC_BACKUP_KEEP_DAYS": "14",
            "ROOMUSIC_LAN_URL": "",
            "ROOMUSIC_INSIGHTS_DISABLED": "false",
            "ROOMUSIC_INSIGHTS_URL": "",
            "ROOMUSIC_SOURCE_URL": "",
            "ROOMUSIC_ALLOWED_ORIGINS": "",
        }
        self.assertEqual(actual, expected)


class BrowseRootsTests(FnosLifecycleTestCase):
    callbacks = ("install_callback", "config_callback", "upgrade_callback")

    def run_callback(self, callback, paths=None, *, share=None):
        env = self.env.copy()
        if paths is not None:
            env["TRIM_DATA_ACCESSIBLE_PATHS"] = paths
        if share is not None:
            env["TRIM_DATA_SHARE_PATHS"] = share
        self.assert_exit_code(self.run_command("bash", DEPLOY / "cmd" / callback, env=env), 0)

    def assert_roots(self, *paths):
        self.assertEqual(
            self.browse_roots.read_text(encoding="utf-8"),
            "\n".join((self.share, *paths)) + "\n",
        )

    def test_callbacks_normalize_deduplicate_and_filter_roots(self):
        albums = "/volume-test/音乐"
        concerts = '/volume-test/现场 "引号"\\专辑 ${TITLE}'
        invalid = [
            "/", "relative/music", "/volume-test/../library", "/volume-test/parent/..",
            "/volume-test/带\n换行", "/volume-test/带\t制表符", "/volume-test/带\x01控制字符",
            "/volume-test/带\x7f删除字符",
        ]
        for system in ("proc", "sys", "dev", "etc", "usr", "bin", "sbin",
                       "lib", "lib32", "lib64", "libx32", "boot", "run"):
            invalid.extend((f"/{system}", f"/{system}/nested/music"))
        candidates = [*invalid, "//volume-test//音乐/./", self.share, albums, concerts,
                      concerts + "/"]
        for callback in self.callbacks:
            with self.subTest(callback=callback):
                self.browse_roots.write_text(
                    f"{self.share}\n/volume-test/旧授权\n", encoding="utf-8",
                )
                self.run_callback(callback, ":".join(candidates),
                                  share="//volume-test//ROOMusic 共享/./")
                self.assert_roots(albums, concerts)

    def test_unset_authorizations_keep_existing_roots(self):
        saved = "/volume-test/已授权"
        for callback in self.callbacks:
            with self.subTest(callback=callback):
                self.browse_roots.write_text(f"/volume-test/旧共享\n{saved}\n", encoding="utf-8")
                self.run_callback(callback)
                self.assert_roots(saved)

    def test_explicit_empty_authorizations_leave_only_share(self):
        for callback in self.callbacks:
            with self.subTest(callback=callback):
                self.browse_roots.write_text(
                    f"{self.share}\n/volume-test/已授权\n", encoding="utf-8",
                )
                self.run_callback(callback, "")
                self.assert_roots()
                self.run_callback(callback)
                self.assert_roots()

    def test_callbacks_import_saved_docker_authorizations(self):
        legacy = self.pkgvar / "accessible_paths"
        saved = "/volume-test/旧版授权"
        legacy.write_text(f"{saved}/.:{self.share}:{saved}:/proc/ignored", encoding="utf-8")
        for callback in self.callbacks:
            with self.subTest(callback=callback):
                self.browse_roots.unlink(missing_ok=True)
                self.run_callback(callback)
                self.assert_roots(saved)


class UninstallCallbackTests(FnosLifecycleTestCase):
    def setUp(self):
        super().setUp()
        (self.pkgvar / "data").mkdir()
        self.data_files = {
            self.pkgvar / "settings.json": "{}",
            self.pkgvar / "data/library.db": "合成数据库",
            self.pkgvar / ".state": "合成状态",
        }
        for path, content in self.data_files.items():
            path.write_text(content, encoding="utf-8")

    def run_callback(self, choice=None):
        env = self.env.copy()
        if choice is not None:
            env["wizard_app_data"] = choice
        self.assert_exit_code(self.run_command("bash", DEPLOY / "cmd/uninstall_callback", env=env), 0)

    def test_delete_clears_app_data_without_touching_external_directories(self):
        external = self.folder / "external"
        external.mkdir()
        external_file = external / "external.txt"
        external_file.write_text("外部文件", encoding="utf-8")
        (self.pkgvar / "external-link").symlink_to(external, target_is_directory=True)

        share = self.folder / "ROOMusic 共享"
        share.mkdir()
        shared_file = share / "track.flac"
        shared_file.write_text("合成音乐文件", encoding="utf-8")
        self.env["TRIM_DATA_SHARE_PATHS"] = str(share)

        self.run_callback("delete")

        self.assertTrue(self.pkgvar.is_dir())
        self.assertEqual(list(self.pkgvar.iterdir()), [])
        self.assertEqual(external_file.read_text(encoding="utf-8"), "外部文件")
        self.assertEqual(shared_file.read_text(encoding="utf-8"), "合成音乐文件")

    def test_keep_and_unset_choice_preserve_app_data(self):
        for choice in ("keep", None):
            with self.subTest(choice=choice):
                self.run_callback(choice)
                for path, content in self.data_files.items():
                    self.assertEqual(path.read_text(encoding="utf-8"), content, path.name)

    @unittest.skipIf(os.geteuid() == 0, "root 可以删除只读目录中的文件")
    def test_delete_succeeds_when_some_entries_cannot_be_removed(self):
        locked = self.pkgvar / "locked"
        locked.mkdir()
        blocked_file = locked / "library.db"
        blocked_file.write_text("合成旧数据库", encoding="utf-8")
        self.addCleanup(locked.chmod, 0o700)
        locked.chmod(0o500)

        self.run_callback("delete")

        self.assertEqual(list(self.pkgvar.iterdir()), [locked])
        self.assertEqual(blocked_file.read_text(encoding="utf-8"), "合成旧数据库")


class UninstallWizardTests(unittest.TestCase):
    def test_app_data_radio_defaults_to_keep_and_offers_delete(self):
        wizard = json.loads((DEPLOY / "wizard/uninstall").read_text(encoding="utf-8"))
        fields = [item for step in wizard for item in step["items"]
                  if item.get("field") == "wizard_app_data"]
        self.assertEqual(len(fields), 1)
        field = fields[0]
        self.assertEqual(field["type"], "radio")
        self.assertEqual(field["initValue"], "keep")
        self.assertEqual({option["value"] for option in field["options"]}, {"keep", "delete"})


class FnosRuntimeTestCase(FnosLifecycleTestCase):
    def setUp(self):
        super().setUp()
        self.pid_file = self.pkgvar / "roomusic.pid"
        self.app_log = self.pkgvar / "app.log"
        self.calls = self.pkgvar / "roomusic-calls"
        roomusic = self.app / "bin/roomusic"
        roomusic.parent.mkdir(parents=True)
        roomusic.write_text(f"#!{sys.executable}\n{FAKE_ROOMUSIC}", encoding="utf-8")
        roomusic.chmod(0o755)

        # common 会重置 PATH。用 Bash 启动文件替换外部调用及测试等待。
        bash_env = self.folder / "bash-env"
        bash_env.write_text(
            """sleep() {
  if [[ ${0##*/} == run-roomusic && $1 == 5 ]]; then
    command sleep 0.05
  elif [[ ${0##*/} == main && ${FNOS_TEST_EXPIRE_START:-} == 1 && ${FUNCNAME[1]} == start ]]; then
    local deadline=$((SECONDS + 3))
    until [[ -e $TRIM_PKGVAR/child-ready ]] || (( SECONDS >= deadline )); do
      command sleep 0.02
    done
    SECONDS=$((SECONDS + 100))
  elif [[ ${0##*/} == main && ${FNOS_TEST_EXPIRE_STOP:-} == 1 && $1 == 1 ]]; then
    local deadline=$((SECONDS + 3))
    until [[ -e $TRIM_PKGVAR/received-term ]] || (( SECONDS >= deadline )); do
      command sleep 0.02
    done
    SECONDS=$((SECONDS + 60))
  else
    command sleep "$@"
  fi
}
""",
            encoding="utf-8",
        )
        self.env["BASH_ENV"] = str(bash_env)

    def app_calls(self):
        if not self.calls.exists():
            return []
        return [json.loads(line) for line in self.calls.read_text(encoding="utf-8").splitlines()]

    def wait_for(self, condition, message):
        deadline = time.monotonic() + 5
        while time.monotonic() < deadline:
            if condition():
                return
            time.sleep(0.02)
        self.fail(message)

    def kill_test_group(self, pgid):
        try:
            os.killpg(pgid, signal.SIGKILL)
        except ProcessLookupError:
            pass


class MainLifecycleTests(FnosRuntimeTestCase):
    def setUp(self):
        super().setUp()
        self.supervisor_pid = None
        self.addCleanup(self.cleanup_main_group)
        self.legacy_root = self.pkgvar / "postgres/18"

    def cleanup_main_group(self):
        pid = self.supervisor_pid
        if pid is None and self.pid_file.exists():
            pid = int(self.pid_file.read_text(encoding="utf-8"))
        if pid is not None:
            self.kill_test_group(pid)

    def port_socket(self):
        for table in Path("/proc/net").glob("tcp*"):
            for row in table.read_text(encoding="utf-8").splitlines()[1:]:
                fields = row.split()
                if int(fields[1].rsplit(":", 1)[1], 16) == PORT and fields[3] == "0A":
                    self.skipTest(f"测试前端口 {PORT} 已被占用")
        listener = socket.socket()
        listener.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
        try:
            listener.bind(("127.0.0.1", PORT))
            listener.listen()
        except OSError as error:
            listener.close()
            if error.errno == errno.EADDRINUSE:
                self.skipTest(f"测试前端口 {PORT} 已被占用")
            raise
        return listener

    def require_free_port(self):
        with self.port_socket():
            pass

    def main(self, action, **settings):
        result = self.run_command("bash", DEPLOY / "cmd/main", action, env={**self.env, **settings})
        if action == "start" and self.pid_file.exists():
            self.supervisor_pid = int(self.pid_file.read_text(encoding="utf-8"))
        return result

    def start_live(self, **settings):
        result = self.main("start", **settings)
        if self.temp_log.exists():
            result.stderr += self.temp_log.read_text(encoding="utf-8")
        self.assert_exit_code(result, 0)
        self.assertIsNotNone(self.supervisor_pid)
        self.assertEqual(os.getpgid(self.supervisor_pid), self.supervisor_pid)

    def group_members(self, pgid):
        members = []
        for stat in Path("/proc").glob("[0-9]*/stat"):
            try:
                fields = stat.read_text(encoding="utf-8").rsplit(")", 1)[1].split()
            except (FileNotFoundError, ProcessLookupError):
                continue
            # stat 的 comm 字段可含空格和括号。退出后的僵尸已没有可运行的进程。
            if int(fields[2]) == pgid and fields[0] not in ("Z", "X"):
                members.append(int(stat.parent.name))
        return members

    def process_alive(self, pid):
        try:
            state = Path(f"/proc/{pid}/stat").read_text(encoding="utf-8").rsplit(")", 1)[1].split()[0]
        except (FileNotFoundError, ProcessLookupError):
            return False
        return state not in ("Z", "X")

    def start_group(self, mode):
        self.require_free_port()
        self.start_live(FNOS_TEST_MODE=mode)
        app, = self.app_calls()
        worker = int((self.pkgvar / "worker.pid").read_text(encoding="utf-8"))
        self.assertEqual(os.getpgid(app["pid"]), self.supervisor_pid)
        self.assertEqual(os.getpgid(worker), self.supervisor_pid)

    def test_start_returns_zero_when_live_and_writes_pid(self):
        self.require_free_port()
        self.start_live(TRIM_DATA_ACCESSIBLE_PATHS="/volume-test/音乐")
        self.assertEqual([call["args"] for call in self.app_calls()], [[]])
        self.assertEqual(self.browse_roots.read_text(encoding="utf-8"),
                         f"{self.share}\n/volume-test/音乐\n")
        for path in ("data", "backups", "secrets", "run", "pgdata"):
            with self.subTest(directory=path):
                self.assertEqual((self.pkgvar / path).stat().st_mode & 0o777, 0o700)
        self.assert_exit_code(self.main("stop"), 0)

    def test_start_times_out_when_liveness_never_answers(self):
        # wait 模式的合成应用在运行但不监听端口；等待上限到期后停止进程组并附日志。
        self.require_free_port()
        self.app_log.write_text("合成历史日志\n", encoding="utf-8")
        result = self.main("start", FNOS_TEST_MODE="wait", FNOS_TEST_EXPIRE_START="1")
        self.assert_exit_code(result, 1)
        app, = self.app_calls()
        self.assertEqual(app["args"], [])
        self.assertTrue((self.pkgvar / "received-term").exists())
        self.assertFalse(self.pid_file.exists())
        self.wait_for(lambda: not self.process_alive(app["pid"]), "合成应用仍在运行")
        log = self.temp_log.read_text(encoding="utf-8")
        self.assertIn("ROOMusic 启动失败或等待端口响应超时。", log.splitlines())
        self.assertIn("合成历史日志", log)

    def test_start_reports_log_tail_after_repeated_failures(self):
        self.require_free_port()
        self.app_log.write_text(
            "日志开头\n" + "合成历史日志\n" * 39, encoding="utf-8",
        )
        self.assert_exit_code(self.main("start", FNOS_TEST_MODE="fail"), 1)
        self.assertEqual(len(self.app_calls()), 5)
        self.assertFalse(self.pid_file.exists())
        log = self.temp_log.read_text(encoding="utf-8")
        self.assertEqual(log.splitlines()[0], "ROOMusic 启动失败或等待端口响应超时。")
        self.assertIn("合成启动错误，第 5 次", log)
        self.assertIn("连续 5 次", log)
        self.assertEqual(log.splitlines()[1:],
                         self.app_log.read_text(encoding="utf-8").splitlines()[-30:])

    def test_start_reports_occupied_port(self):
        with self.port_socket():
            self.assert_exit_code(self.main("start"), 1)
        self.assertIn(
            "38988 端口被占用，ROOMusic 无法启动。请停止占用该端口的程序"
            "（例如用 Compose 安装的另一份 ROOMusic）后重新启动。",
            self.temp_log.read_text(encoding="utf-8").splitlines(),
        )
        self.assertEqual(self.app_calls(), [])
        self.assertFalse(self.pid_file.exists())

    def assert_migration_call(self, call):
        self.assertEqual(call["args"], [
            "migrate-legacy-db", "--from", str(self.legacy_root),
            "--music-prefix", f"/music={self.share}",
        ])
        self.assertEqual(call["locpath"], str(self.app / "locale"))

    def test_start_migrates_legacy_database_before_launch(self):
        self.require_free_port()
        (self.legacy_root / "roomusic").mkdir(parents=True)
        self.start_live(TRIM_DATA_SHARE_PATHS=f"{self.share}/./")
        migration, launch = self.app_calls()
        self.assert_migration_call(migration)
        self.assertEqual(launch["args"], [])
        self.assert_exit_code(self.main("stop"), 0)

    def test_start_reports_migration_failure_without_launching_supervisor(self):
        self.require_free_port()
        (self.legacy_root / "docker").mkdir(parents=True)
        self.assert_exit_code(self.main("start", FNOS_TEST_MIGRATION_EXIT="17"), 1)
        migration, = self.app_calls()
        self.assert_migration_call(migration)
        self.assertIn("合成数据库迁移日志", self.temp_log.read_text(encoding="utf-8"))
        self.assertFalse(self.pid_file.exists())

    def test_start_skips_migration_when_new_database_exists(self):
        self.require_free_port()
        (self.legacy_root / "roomusic").mkdir(parents=True)
        (self.pkgvar / "pgdata/roomusic").mkdir(parents=True)
        self.start_live()
        self.assertEqual([call["args"] for call in self.app_calls()], [[]])
        self.assert_exit_code(self.main("stop"), 0)

    def test_stop_terminates_process_group_and_removes_pid_file(self):
        self.start_group("graceful-group")
        self.assert_exit_code(self.main("stop"), 0)
        self.assertTrue((self.pkgvar / "received-term").exists())
        self.assertFalse(self.pid_file.exists())
        self.wait_for(lambda: not self.group_members(self.supervisor_pid), "进程组仍有存活进程")

    def test_stop_kills_process_group_after_term_timeout(self):
        self.start_group("stubborn-group")
        self.assert_exit_code(self.main("stop", FNOS_TEST_EXPIRE_STOP="1"), 0)
        self.assertTrue((self.pkgvar / "received-term").exists())
        self.assertFalse(self.pid_file.exists())
        self.wait_for(lambda: not self.group_members(self.supervisor_pid), "进程组仍有存活进程")

    def test_stop_cleans_up_descendant_when_supervisor_exits_first(self):
        # 当前 stop 在守护进程退出后结束等待，未清理同一进程组的残留子进程。
        self.start_group("orphan-group")
        worker = int((self.pkgvar / "worker.pid").read_text(encoding="utf-8"))
        self.assert_exit_code(self.main("stop"), 0)
        self.assertFalse(self.pid_file.exists())
        self.assertNotIn(worker, self.group_members(self.supervisor_pid))

    def test_stop_ignores_unreaped_zombie_group(self):
        with subprocess.Popen(
            ["bash", "-c", "printf 'worker ) (one)' > /proc/self/comm"], start_new_session=True,
        ) as child:
            os.waitid(os.P_PID, child.pid, os.WEXITED | os.WNOWAIT)
            os.killpg(child.pid, 0)
            self.pid_file.write_text(str(child.pid), encoding="utf-8")
            self.assert_exit_code(self.main("stop"), 0)
            self.assertFalse(self.pid_file.exists())

    def test_status_requires_running_supervisor_and_live_http_response(self):
        self.require_free_port()
        self.assert_exit_code(self.main("status"), 3)
        self.start_live()
        self.assert_exit_code(self.main("status"), 0)
        saved_pid = self.pid_file.with_suffix(".saved")
        self.pid_file.rename(saved_pid)
        try:
            self.assert_exit_code(self.main("status"), 3)
        finally:
            saved_pid.rename(self.pid_file)
        (self.pkgvar / "not-live").touch()
        self.assert_exit_code(self.main("status"), 3)
        self.assert_exit_code(self.main("stop"), 0)
        self.assert_exit_code(self.main("status"), 3)


class SupervisorTests(FnosRuntimeTestCase):
    def supervise(self, mode):
        self.app_log.touch()
        process = subprocess.Popen(
            ["bash", DEPLOY / "cmd/run-roomusic"], cwd=self.folder,
            env={**self.env, "FNOS_TEST_MODE": mode}, stdin=subprocess.DEVNULL,
            stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL, start_new_session=True,
        )
        self.addCleanup(process.wait, 5)
        self.addCleanup(self.kill_test_group, process.pid)
        return process

    def test_restarts_after_nonzero_exit_and_stops_after_zero_exit(self):
        supervisor = self.supervise("retry")
        self.assertEqual(supervisor.wait(timeout=10), 0)
        self.assertEqual([call["args"] for call in self.app_calls()], [[], []])

    def test_stops_after_five_quick_failures(self):
        supervisor = self.supervise("fail")
        self.assertEqual(supervisor.wait(timeout=10), 1)
        self.assertEqual([call["args"] for call in self.app_calls()], [[], [], [], [], []])
        self.wait_for(
            lambda: "连续 5 次在 60 秒内异常退出" in self.app_log.read_text(encoding="utf-8"),
            "应用日志缺少停止重启的说明",
        )

    def test_term_is_forwarded_to_child_and_supervisor_exits_zero(self):
        supervisor = self.supervise("wait")
        self.wait_for((self.pkgvar / "child-ready").exists, "合成应用未安装 TERM 处理器")
        supervisor.terminate()
        self.assertEqual(supervisor.wait(timeout=10), 0)
        self.assertTrue((self.pkgvar / "received-term").exists())


class BuildPackageTests(FnosPackageTestCase):
    def setUp(self):
        super().setUp()
        self.calls = self.folder / "external-calls"
        self.calls.touch()
        bin_dir = self.folder / "bin"
        bin_dir.mkdir()
        for name in ("docker", "curl"):
            fake = bin_dir / name
            fake.write_text(
                f"#!{sys.executable}\n"
                "import json\nimport os\nfrom pathlib import Path\nimport sys\n"
                'with Path(os.environ["FNOS_TEST_CALLS"]).open("a", encoding="utf-8") as calls:\n'
                '    calls.write(json.dumps([Path(sys.argv[0]).name, *sys.argv[1:]]) + "\\n")\n'
                "sys.exit(99)\n",
                encoding="utf-8",
            )
            fake.chmod(0o755)
        self.env.update(PATH=f"{bin_dir}{os.pathsep}{self.env['PATH']}",
                        FNOS_TEST_CALLS=str(self.calls), RUNNER_TEMP=str(self.folder / "runner"))
        self.out = self.folder / "out"

    def prepare(self, platform, notes):
        changelog = self.folder / "notes.md"
        changelog.write_text(notes, encoding="utf-8")
        return self.run_command(
            "bash", "-c", 'source "$1"\nshift\nprepare_package "$@"', "bash", BUILD,
            VERSION, platform, self.folder / platform, changelog,
        )

    def test_prepare_replaces_manifest_with_plain_text_chinese_changelog(self):
        notes = (
            "合成更新说明。\n\n"
            "## 改进\n"
            "- **小标题。** 正文\n"
            "  * 查看[使用说明](https://example.invalid/guide)， 打开 `专辑\\现场`。\n"
            "---\nSynthetic release notes.\n"
        )
        changelog = (
            'changelog="""合成更新说明。\n\n'
            "【改进】\n"
            "小标题。正文\n"
            '查看使用说明，打开 专辑\\现场。"""'
        )
        for platform in ("x86", "arm"):
            with self.subTest(platform=platform):
                self.assert_exit_code(self.prepare(platform, notes), 0)
                package = self.folder / platform
                manifest = (package / "manifest").read_text(encoding="utf-8")
                self.assertIn(f"version={VERSION}", manifest.splitlines())
                self.assertIn(f"platform={platform}", manifest.splitlines())
                self.assertIn(f"\n{changelog}\n", manifest)
                self.assertNotIn(r"\n", manifest)
                for placeholder in ("@VERSION@", "@PLATFORM@", "@CHANGELOG@"):
                    self.assertNotIn(placeholder, manifest)
                self.assertNotIn("Synthetic release notes.", manifest)
                self.assertEqual((package / "wizard/uninstall").read_bytes(),
                                 (DEPLOY / "wizard/uninstall").read_bytes())
        self.assertEqual(self.calls.read_text(encoding="utf-8"), "")

    def test_prepare_rejects_missing_separator_or_empty_chinese_changelog(self):
        samples = {
            "更新说明缺少中英文分隔行": "合成更新说明。\n一句含 --- 的说明。\n",
            "中文更新说明为空": " \n\t\n---\nSynthetic release notes.\n",
        }
        for error, notes in samples.items():
            with self.subTest(error=error):
                result = self.prepare("x86", notes)
                self.assert_exit_code(result, 1)
                self.assertIn(error, result.stderr)

    def test_copy_release_uses_default_source_image_or_explicit_override(self):
        override = "example.invalid/synthetic/roomusic:fixture"
        for platform, image in (("linux/amd64", None), ("linux/arm64", override)):
            with self.subTest(platform=platform, image=image):
                self.calls.write_text("", encoding="utf-8")
                env = self.env.copy()
                if image is not None:
                    env["FNOS_SOURCE_IMAGE"] = image
                result = self.run_command(
                    "bash", "-c", 'source "$1"\nshift\ncopy_release "$@"', "bash", BUILD,
                    VERSION, platform, self.folder / "app", env=env,
                )
                # 假 Docker 记录 create 的参数后退出，避免进入文件提取。
                self.assert_exit_code(result, 99)
                self.assertEqual(
                    [json.loads(line) for line in self.calls.read_text(encoding="utf-8").splitlines()],
                    [["docker", "create", "--platform", platform, image or f"ghcr.io/qlqqs/roomusic:{VERSION}"]],
                )

    def test_cli_rejects_invalid_argument_count_version_platform_and_flag(self):
        valid = (VERSION, "x86", self.out)
        samples = [
            ((), "用法"),
            (valid[:2], "用法"),
            ((*valid, "--nosign", "extra"), "用法"),
            (("v1.2.3", "x86", self.out, "--nosign"), "版本须为 X.Y.Z"),
            (("1.2", "x86", self.out, "--nosign"), "版本须为 X.Y.Z"),
            ((VERSION, "amd64", self.out, "--nosign"), "平台须为 x86 或 arm"),
            ((*valid, "--unsigned"), "用法"),
        ]
        for args, error in samples:
            with self.subTest(args=args):
                result = self.run_command("bash", BUILD, *args)
                self.assert_exit_code(result, 2)
                self.assertIn(error, result.stderr)
        self.assertEqual(self.calls.read_text(encoding="utf-8"), "")

    def test_cli_requires_both_signing_files_before_downloading_or_using_docker(self):
        signing_files = {
            "FNOS_DEVELOPER_KEY_FILE": self.folder / "synthetic-key",
            "FNOS_DEVELOPER_CRT_FILE": self.folder / "synthetic-cert",
        }
        for file in signing_files.values():
            file.write_text("合成内容\n", encoding="utf-8")
        samples = [{}, {"FNOS_DEVELOPER_KEY_FILE": str(signing_files["FNOS_DEVELOPER_KEY_FILE"])},
                   {"FNOS_DEVELOPER_CRT_FILE": str(signing_files["FNOS_DEVELOPER_CRT_FILE"])}]
        for present in samples:
            with self.subTest(present=list(present)):
                result = self.run_command("bash", BUILD, VERSION, "x86", self.out,
                                          env={**self.env, **present})
                self.assert_exit_code(result, 1)
                for name in signing_files:
                    self.assertIn(name, result.stderr)
        self.assertEqual(self.calls.read_text(encoding="utf-8"), "")
        self.assertFalse(self.out.exists())

    def test_cli_signing_requires_source_image_digest(self):
        signing = {}
        for name in ("FNOS_DEVELOPER_KEY_FILE", "FNOS_DEVELOPER_CRT_FILE"):
            file = self.folder / name.lower()
            file.write_text("合成内容\n", encoding="utf-8")
            signing[name] = str(file)
        for image in (None, f"ghcr.io/qlqqs/roomusic:{VERSION}", "example.invalid/roomusic:sha256-fixture"):
            with self.subTest(image=image):
                env = {**self.env, **signing}
                if image is not None:
                    env["FNOS_SOURCE_IMAGE"] = image
                result = self.run_command("bash", BUILD, VERSION, "x86", self.out, env=env)
                self.assert_exit_code(result, 1)
                self.assertIn("FNOS_SOURCE_IMAGE", result.stderr)
                self.assertIn("@sha256:", result.stderr)
        self.assertEqual(self.calls.read_text(encoding="utf-8"), "")
        self.assertFalse(self.out.exists())

        # 带摘要时通过这项检查，继续去下载打包工具（假 curl 在此退出）。
        image = "ghcr.io/qlqqs/roomusic@sha256:" + "0" * 64
        result = self.run_command("bash", BUILD, VERSION, "x86", self.out,
                                  env={**self.env, **signing, "FNOS_SOURCE_IMAGE": image})
        self.assertNotEqual(result.returncode, 0)
        self.assertNotIn("FNOS_SOURCE_IMAGE", result.stderr)
        self.assertEqual(json.loads(self.calls.read_text(encoding="utf-8").splitlines()[0])[0], "curl")


if __name__ == "__main__":
    unittest.main(verbosity=2)
