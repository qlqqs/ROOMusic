#!/usr/bin/env python3
"""用合成数据验证飞牛 Compose 渲染与 fpk 打包准备。"""

import json
import os
from pathlib import Path
import shutil
import subprocess
import tarfile
import tempfile
import unittest


ROOT = Path(__file__).resolve().parents[2]
DEPLOY = ROOT / "deploy/fnos"
BUILD = ROOT / "scripts/build-fnos-fpk.sh"
VERSION = "1.2.3"
SOURCE_TEMPLATE = DEPLOY / "app/docker/docker-compose.yaml.tpl"


class FnosPackageTestCase(unittest.TestCase):
    def setUp(self):
        temp = ROOT / "temp"
        temp.mkdir(exist_ok=True)
        fixture = tempfile.TemporaryDirectory(prefix="fnos-test-", dir=temp)
        self.addCleanup(fixture.cleanup)
        self.folder = Path(fixture.name)
        self.env = {
            key: value for key, value in os.environ.items()
            if not key.startswith(("TRIM_", "FNOS_", "COMPOSE_"))
        }

    def run_command(self, *args, env=None):
        return subprocess.run(args, cwd=self.folder, env=self.env if env is None else env,
                              text=True, capture_output=True, timeout=20)

    def assert_exit_code(self, result, code):
        self.assertEqual(result.returncode, code, result.stdout + result.stderr)


class FnosComposeTestCase(FnosPackageTestCase):
    def setUp(self):
        super().setUp()
        self.template = self.folder / "template.yaml.tpl"
        self.output = self.folder / "docker-compose.yaml"
        pkgvar = self.folder / "pkgvar"
        pkgvar.mkdir()
        self.state = pkgvar / "accessible_paths"
        self.share = "/volume-test/ROOMusic"
        self.template.write_text(SOURCE_TEMPLATE.read_text(encoding="utf-8").replace(
            "@VERSION@", VERSION), encoding="utf-8")
        self.env.update(
            FNOS_COMPOSE_TEMPLATE=str(self.template), FNOS_COMPOSE_OUTPUT=str(self.output),
            TRIM_APPDEST=str(self.folder / "app"), TRIM_PKGVAR=str(pkgvar),
            TRIM_DATA_SHARE_PATHS=self.share, TRIM_SYS_TIMEZONE="Asia/Shanghai",
            TRIM_UID="1000", TRIM_GID="1000",
        )


class RenderComposeTests(FnosComposeTestCase):
    def render(self, paths=None, *, missing=None):
        env = self.env.copy()
        if paths is not None:
            env["TRIM_DATA_ACCESSIBLE_PATHS"] = paths
        if missing is not None:
            del env[missing]
        return self.run_command("bash", DEPLOY / "cmd/render-compose", env=env)

    def render_success(self, paths=None):
        self.assert_exit_code(self.render(paths), 0)
        compose = self.output.read_text(encoding="utf-8")
        self.assertNotIn("${TRIM_", compose)
        self.assertNotIn("@ACCESSIBLE_VOLUMES@", compose)
        return compose

    def compose_config(self, path):
        result = self.run_command(
            "docker", "compose", "-p", self.folder.name, "-f", path,
            "config", "--format", "json",
        )
        self.assert_exit_code(result, 0)
        return json.loads(result.stdout)

    def require_docker(self):
        for args in [("info", "--format", "{{.ServerVersion}}"), ("compose", "version")]:
            try:
                available = self.run_command("docker", *args)
            except (FileNotFoundError, subprocess.TimeoutExpired) as error:
                self.skipTest(f"Docker 不可用：{error}")
            if available.returncode != 0:
                self.skipTest(f"Docker 或 Compose 不可用：{available.stderr.strip()}")

    def test_filters_invalid_reserved_shared_and_duplicate_paths(self):
        allowed = ["/volume-test/音乐", "/volume-test/现场"]
        reserved = (
            "app", "data", "music", "run", "tmp", "deploy", "backups", "proc", "sys",
            "dev", "etc", "usr", "bin", "sbin", "lib", "lib32", "lib64", "libx32",
            "boot", "root", "var", "opt", ".dockerenv",
        )
        invalid = [
            "relative/music", "/volume-test/../library", "/volume-test/parent/..",
            "/volume-test/带\n换行", "/volume-test/带\t制表符", "/volume-test/带\x01控制字符",
            "/", self.share,
        ]
        for name in reserved:
            invalid.extend((f"/{name}", f"/{name}/nested/music"))

        expected_paths = ":".join(allowed)
        expected_compose = self.render_success(expected_paths)
        for path in allowed:
            self.assertIn(path, expected_compose)
        candidates = [*invalid, allowed[0], *allowed, allowed[1]]
        self.assertEqual(self.render_success(":".join(candidates)), expected_compose)
        self.assertEqual(self.state.read_text(encoding="utf-8"), expected_paths)

    def test_unset_authorizations_use_saved_paths(self):
        saved = "/volume-test/已授权"
        self.state.write_text(saved, encoding="utf-8")
        compose = self.render_success()
        self.assertIn(saved, compose)
        self.assertEqual(self.state.read_text(encoding="utf-8"), saved)

    def test_explicit_authorizations_replace_saved_paths(self):
        previous = "/volume-test/旧授权"
        new = "/volume-test/新授权"
        self.state.write_text(previous, encoding="utf-8")
        compose = self.render_success(new)
        self.assertIn(new, compose)
        self.assertNotIn(previous, compose)
        self.assertEqual(self.state.read_text(encoding="utf-8"), new)

    def test_explicit_empty_authorizations_revoke_all_paths(self):
        previous = "/volume-test/已授权"
        self.state.write_text(previous, encoding="utf-8")
        self.assertNotIn(previous, self.render_success(""))
        self.assertEqual(self.state.read_text(encoding="utf-8"), "")
        self.assertNotIn(previous, self.render_success())

    def test_missing_required_variables_leave_no_partial_output(self):
        required = ("TRIM_DATA_SHARE_PATHS", "TRIM_APPDEST", "TRIM_PKGVAR",
                    "TRIM_SYS_TIMEZONE", "TRIM_UID", "TRIM_GID")
        for name in required:
            with self.subTest(variable=name):
                result = self.render("/volume-test/已授权", missing=name)
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertFalse(self.output.exists())
                self.assertEqual(list(self.folder.glob(f"{self.output.name}.*")), [])
                self.assertFalse(self.state.exists())

    def test_compose_config_loads_authorized_bind_mounts(self):
        self.require_docker()
        paths = ["/volume-test/albums", "/volume-test/concerts"]
        self.render_success(":".join(paths))
        services = self.compose_config(self.output)["services"]
        self.assertEqual(set(services), {"app"})
        app = services["app"]
        self.assertEqual(app["user"], "0:0")
        self.assertEqual(app["environment"]["PUID"], self.env["TRIM_UID"])
        self.assertEqual(app["environment"]["PGID"], self.env["TRIM_GID"])
        self.assertNotIn("ROOMUSIC_DATABASE_URL", app["environment"])
        volumes = app["volumes"]
        for name, target in (("postgres", "/var/lib/postgresql"), ("secrets", "/run/secrets")):
            mount, = [volume for volume in volumes if volume["target"] == target]
            self.assertEqual(mount["source"], f'{self.env["TRIM_PKGVAR"]}/{name}')
            self.assertFalse(mount.get("read_only"))
        self.assert_bind_mount(volumes, self.share, "/music")
        for path in paths:
            with self.subTest(path=path):
                self.assert_bind_mount(volumes, path, path)

    def test_compose_config_preserves_special_characters_in_paths(self):
        self.require_docker()
        path = '/volume-test/现场 "引号"\\专辑 $FNOS_TEST_TITLE ${FNOS_TEST_ARTIST}'
        self.env.update(FNOS_TEST_PATH=path, FNOS_TEST_TITLE="插值标题", FNOS_TEST_ARTIST="插值艺人")
        self.render_success(path)
        volumes = self.compose_config(self.output)["services"]["app"]["volumes"]

        # config 序列化时可能重新转义美元符。由环境变量直接传入原路径，让 Compose 生成对照值。
        reference = self.folder / "reference.json"
        reference.write_text(json.dumps({"services": {"app": {
            "image": f"qlqqs/roomusic:{VERSION}",
            "volumes": [{"type": "bind", "source": "${FNOS_TEST_PATH}",
                         "target": "${FNOS_TEST_PATH}", "bind": {"create_host_path": False}}],
        }}}), encoding="utf-8")
        expected, = self.compose_config(reference)["services"]["app"]["volumes"]
        self.assert_bind_mount(volumes, expected["source"], expected["target"])

    def assert_bind_mount(self, volumes, source, target):
        matches = [volume for volume in volumes if volume["target"] == target]
        self.assertEqual(len(matches), 1, volumes)
        mount = matches[0]
        self.assertEqual(mount["type"], "bind")
        self.assertEqual(mount["source"], source)
        self.assertIs(mount.get("bind", {}).get("create_host_path", False), False)


class UpgradeCallbackTests(FnosComposeTestCase):
    container = "roomusic-fnos-postgres"

    def setUp(self):
        super().setUp()
        self.calls = self.folder / "docker-calls"
        bin_dir = self.folder / "bin"
        bin_dir.mkdir()
        docker = bin_dir / "docker"
        docker.write_text(
            """#!/usr/bin/env python3
import json
import os
from pathlib import Path
import sys

args = sys.argv[1:]
compose_exists = Path(os.environ["FNOS_COMPOSE_OUTPUT"]).exists()
with Path(os.environ["FNOS_TEST_CALLS"]).open("a", encoding="utf-8") as calls:
    calls.write(json.dumps([args, compose_exists]) + "\\n")

if args[0] in ("inspect", "stop"):
    sys.exit(int(os.environ[f"FNOS_TEST_{args[0].upper()}_EXIT"]))
sys.exit(0 if args[0] == "rm" else 99)
""",
            encoding="utf-8",
        )
        docker.chmod(0o755)
        self.env.update(PATH=f"{bin_dir}{os.pathsep}{self.env['PATH']}",
                        FNOS_TEST_CALLS=str(self.calls))

    def upgrade(self, *, inspect_exit=0, stop_exit=0):
        env = dict(self.env, FNOS_TEST_INSPECT_EXIT=str(inspect_exit),
                   FNOS_TEST_STOP_EXIT=str(stop_exit))
        return self.run_command("bash", DEPLOY / "cmd/upgrade_callback", env=env)

    def assert_docker_calls(self, *expected):
        calls = self.calls.read_text(encoding="utf-8").splitlines()
        self.assertEqual([json.loads(call) for call in calls], [
            [["inspect", "--type", "container", self.container], False],
            *[[args, False] for args in expected],
        ])

    def assert_compose_rendered(self):
        compose = self.output.read_text(encoding="utf-8")
        self.assertIn(f"qlqqs/roomusic:{VERSION}", compose)
        self.assertIn(self.share, compose)
        self.assertNotIn("${TRIM_", compose)

    def test_stops_and_removes_old_postgres_before_rendering(self):
        self.assert_exit_code(self.upgrade(), 0)
        self.assert_docker_calls(["stop", "--time", "60", self.container],
                                 ["rm", self.container])
        self.assert_compose_rendered()

    def test_renders_when_old_postgres_is_absent(self):
        self.assert_exit_code(self.upgrade(inspect_exit=1), 0)
        self.assert_docker_calls()
        self.assert_compose_rendered()

    def test_stop_failure_prevents_removal_and_rendering(self):
        result = self.upgrade(stop_exit=1)
        self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
        self.assert_docker_calls(["stop", "--time", "60", self.container])
        self.assertFalse(self.output.exists())


class BuildPackageTests(FnosPackageTestCase):
    def setUp(self):
        super().setUp()
        self.build = self.folder / "scripts" / BUILD.name
        self.build.parent.mkdir()
        shutil.copyfile(BUILD, self.build)
        shutil.copytree(DEPLOY, self.folder / "deploy/fnos")
        self.calls = self.folder / "external-calls"
        self.calls.touch()
        bin_dir = self.folder / "bin"
        bin_dir.mkdir()
        for name in ("docker", "curl"):
            fake = bin_dir / name
            fake.write_text('#!/bin/sh\nprintf "%s\\n" "${0##*/}" >> "$FNOS_TEST_CALLS"\n'
                            'exit 99\n', encoding="utf-8")
            fake.chmod(0o755)
        self.env.update(PATH=f"{bin_dir}{os.pathsep}{os.environ['PATH']}",
                        FNOS_TEST_CALLS=str(self.calls), RUNNER_TEMP=str(self.folder / "runner"))
        self.out = self.folder / "out"

    def prepare(self, platform, notes):
        changelog = self.folder / "notes.md"
        changelog.write_text(notes, encoding="utf-8")
        return self.run_command(
            "bash", "-c", 'source "$1"\nshift\nprepare_package "$@"', "bash", self.build,
            VERSION, platform, self.folder / platform, changelog,
        )

    def test_prepare_replaces_manifest_and_escapes_chinese_changelog(self):
        notes = ("合成更新说明。\n\n- 保留路径 `专辑\\现场` 与字面 `\\n`。\n"
                 "---\nSynthetic release notes.\n")
        changelog = r'changelog="""合成更新说明。\n\n- 保留路径 `专辑\\现场` 与字面 `\\n`。"""'
        for platform in ("x86", "arm"):
            with self.subTest(platform=platform):
                self.assert_exit_code(self.prepare(platform, notes), 0)
                manifest = (self.folder / platform / "manifest").read_text(encoding="utf-8")
                self.assertIn(f"version={VERSION}", manifest.splitlines())
                self.assertIn(f"platform={platform}", manifest.splitlines())
                self.assertIn(changelog, manifest.splitlines())
                for placeholder in ("@VERSION@", "@PLATFORM@", "@CHANGELOG@"):
                    self.assertNotIn(placeholder, manifest)
        self.assertEqual(self.calls.read_text(encoding="utf-8"), "")

    def test_prepare_rejects_missing_separator_or_empty_chinese_changelog(self):
        samples = {
            "更新说明缺少中英文分隔行": "合成更新说明。\n一句含 --- 的说明。\n",
            "中文更新说明为空": " \n\t\n---\nSynthetic release notes.\n",
        }
        for error, notes in samples.items():
            with self.subTest(error=error):
                result = self.prepare("x86", notes)
                self.assertNotEqual(result.returncode, 0, result.stdout + result.stderr)
                self.assertIn(error, result.stderr)

    def test_prepare_keeps_install_variables_and_sets_compose_image_version(self):
        self.assert_exit_code(self.prepare("x86", "合成更新说明。\n---\nSynthetic.\n"), 0)
        docker = self.folder / "x86/app/docker"
        template = (docker / "docker-compose.yaml.tpl").read_text(encoding="utf-8")
        initial = (docker / "docker-compose.yaml").read_text(encoding="utf-8")
        self.assertIn("@ACCESSIBLE_VOLUMES@", template)
        self.assertNotIn("@ACCESSIBLE_VOLUMES@", initial)
        for compose in (template, initial):
            self.assertIn(f"qlqqs/roomusic:{VERSION}", compose)
            self.assertEqual(compose.count("    image:"), 1)
            self.assertNotIn("@VERSION@", compose)
            for name in ("APPDEST", "PKGVAR", "DATA_SHARE_PATHS", "SYS_TIMEZONE", "UID", "GID"):
                self.assertIn(f"${{TRIM_{name}}}", compose)

    def test_package_includes_only_app_image(self):
        bin_dir = self.folder / "bin"
        docker = bin_dir / "docker"
        docker.write_text(
            """#!/usr/bin/env python3
import io
import json
from pathlib import Path
import sys
import tarfile

command, platform_flag, platform, *args = sys.argv[1:]
assert platform_flag == "--platform" and platform == "linux/amd64"
if command == "pull":
    Path("pulled-images").write_text(json.dumps(args))
else:
    assert command == "save" and args[0] == "-o"
    manifest = json.dumps([{"RepoTags": [image]} for image in args[2:]]).encode()
    entry = tarfile.TarInfo("manifest.json")
    entry.size = len(manifest)
    with tarfile.open(args[1], "w") as archive:
        archive.addfile(entry, io.BytesIO(manifest))
""",
            encoding="utf-8",
        )
        convert = bin_dir / "convert"
        convert.write_text('#!/bin/sh\ncp "$1" "$4"\n', encoding="utf-8")
        convert.chmod(0o755)
        cache = Path(self.env["RUNNER_TEMP"]) / "fnpack"
        cache.mkdir(parents=True)
        fnpack = cache / "fnpack-1.3.4-linux-amd64"
        fnpack.write_text(
            '#!/bin/sh\nset -eu\ntar -czf app.tgz -C "$3/app" docker/images.tar\n'
            'tar -czf org.roomusic.app.fpk app.tgz\n',
            encoding="utf-8",
        )
        fnpack.chmod(0o755)
        icon = self.folder / "frontend/public/icons/icon-512.png"
        icon.parent.mkdir(parents=True)
        icon.write_bytes(b"synthetic icon")
        notes = self.folder / f"docs/releases/v{VERSION}.md"
        notes.parent.mkdir(parents=True)
        notes.write_text("合成更新说明。\n---\nSynthetic.\n", encoding="utf-8")

        # 用合成归档验证打包文件中的镜像清单，跳过下载的 fnpack 二进制校验。
        result = self.run_command(
            "bash", "-c", 'sha256sum() { cat >/dev/null; }\nsource "$1"\nshift\nmain "$@"',
            "bash", self.build, VERSION, "x86", self.out, "--nosign",
        )
        self.assert_exit_code(result, 0)
        image = f"qlqqs/roomusic:{VERSION}"
        self.assertEqual(json.loads((self.folder / "pulled-images").read_text()), [image])
        with (
            tarfile.open(self.out / f"roomusic_{VERSION}_x86.fpk", "r:gz") as package,
            package.extractfile("app.tgz") as app_tar,
            tarfile.open(fileobj=app_tar, mode="r:gz") as app,
            app.extractfile("docker/images.tar") as image_tar,
            tarfile.open(fileobj=image_tar, mode="r:") as archive,
            archive.extractfile("manifest.json") as manifest,
        ):
            self.assertEqual(json.load(manifest), [{"RepoTags": [image]}])

    def test_cli_rejects_invalid_version_platform_and_fourth_argument(self):
        samples = [
            ("v1.2.3", "x86", "--nosign", "版本须为 X.Y.Z"),
            ("1.2", "x86", "--nosign", "版本须为 X.Y.Z"),
            (VERSION, "amd64", "--nosign", "平台须为 x86 或 arm"),
            (VERSION, "x86", "--unsigned", "用法"),
        ]
        for version, platform, flag, error in samples:
            with self.subTest(version=version, platform=platform, flag=flag):
                result = self.run_command("bash", self.build, version, platform, self.out, flag)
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
                result = self.run_command("bash", self.build, VERSION, "x86", self.out,
                                          env={**self.env, **present})
                self.assert_exit_code(result, 1)
                for name in signing_files:
                    self.assertIn(name, result.stderr)
        self.assertEqual(self.calls.read_text(encoding="utf-8"), "")
        self.assertFalse(self.out.exists())


if __name__ == "__main__":
    unittest.main(verbosity=2)
