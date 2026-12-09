"""通过播放区 API 驱动真实编组，并按合成曲目的脉冲编号比较出声时刻。"""

import json
import math
import os
from pathlib import Path
import subprocess
import sys
import time
import urllib.error

import playback
from playback import PLAYBACK, api

SECOND = 1_000_000_000
NAMES = {"receiver": "ROOMusic-Group-Leader", "member": "ROOMusic-Group-Member",
         "classic": "ROOMusic-Group-Classic"}


def wait(label, read, timeout=40):
    end = time.monotonic() + timeout
    while time.monotonic() < end:
        value = read()
        if value:
            return value
        time.sleep(.2)
    raise TimeoutError(label)


class Suite:
    def __init__(self, work, compose):
        self.work, self.compose = work, compose
        self.failures = []
        address = subprocess.check_output([*compose, "port", "app", "8080"], text=True).strip()
        playback.BASE = "http://127.0.0.1:" + address.rsplit(":", 1)[1]

        def ready():
            try:
                with playback.client.open(playback.BASE + "/readyz", timeout=1) as result:
                    return result.status == 200
            except (OSError, urllib.error.URLError):
                return False

        wait("应用未就绪", ready)
        self.tracks = playback.prepare_library()
        api("PUT", "/api/v1/admin/upnp/settings", {
            "enabled": True, "shared": True, "upnp_enabled": False,
            "airplay_enabled": True, "cast_enabled": False,
        })
        self.devices = {}
        for key, name in NAMES.items():
            device = wait(name, lambda: next((d for d in api("GET", PLAYBACK)["devices"]
                                              if d["name"] == name and d["online"]), None))
            if key in ("receiver", "member"):
                # RAOP 公告也会令设备上线，编组演练须等原生端点及该对端的时钟就绪。
                def native_ready():
                    rows = api("GET", "/api/v1/admin/upnp/devices")["items"]
                    row = next((r for r in rows if r["udn"] == device["external_id"] and r["online"]), None)
                    if not row:
                        return False
                    info = row["capabilities"]["airplay"]
                    addr = info.get("airplay_address")
                    if not addr or info["timing_protocol"] != "PTP":
                        return False
                    ip = addr.rsplit(":", 1)[0]
                    return api("GET", "/api/v1/admin/diagnostics/ptp?peer=" + ip)["available"]

                wait(name + " 原生 AirPlay 端点及 PTP 未就绪", native_ready)
            self.devices[key] = device
            api("PUT", f'/api/v1/admin/upnp/devices/{device["external_id"]}/format',
                {"codec": "alac", "max_sample_rate": 44100, "max_bit_depth": 16})
            api("PUT", f'{PLAYBACK}/devices/{device["device_id"]}/volume', {"volume": 1, "muted": False})
        leader = self.devices["receiver"]
        self.zone = f'{PLAYBACK}/zones/{leader["zone_id"]}'
        api("POST", f'{PLAYBACK}/devices/{leader["device_id"]}/activate', {"takeover": False})
        self.command("set_settings", settings={"leveling": "off", "crossfade": False, "gapless": True})

    def command(self, cmd, **args):
        return api("POST", self.zone + "/commands", {"command": cmd, **args})

    def join(self, key):
        api("POST", self.zone + "/group/members", {"device_id": self.devices[key]["device_id"]})

    def remove(self, key):
        api("DELETE", self.zone + "/group/members/" + self.devices[key]["device_id"])

    def run_compose(self, *args):
        return subprocess.check_output([*self.compose, *args], text=True)

    def pulses(self, player, since):
        rows = (self.work / (player + ".pulses")).read_text().splitlines()
        return [(n, at) for n, at in (map(int, row.split()) for row in rows) if at >= since]

    def check(self, ok, message):
        if not ok:
            self.failures.append(message)
            print(message, flush=True)

    def consecutive(self, player, rows, label, tolerance_ms):
        for (n, at), (next_n, next_at) in zip(rows, rows[1:]):
            if n + 1 != next_n or abs((next_at - at) / 1e6 - 1000) > tolerance_ms:
                self.check(False, f"{label} {player} 脉冲 {n}→{next_n}，间隔 {(next_at-at)/1e6:.3f} ms")
                break

    def measure(self, peer, limits, start):
        # 两台都输出首个相同编号的源脉冲时，取较晚的计划出声时刻作为就绪时刻。
        def first_pair():
            members = dict(self.pulses(peer, start))
            for n, at in self.pulses("receiver", start):
                if n in members:
                    return n, at, members[n]

        first, leader_at, member_at = wait(peer + " 未与主设备输出同一源脉冲", first_pair)
        boundary = max(leader_at, member_at) + 60 * SECOND

        def window():
            rows = self.pulses("receiver", leader_at)
            steady = [i for i, (_, at) in enumerate(rows) if at >= boundary]
            if len(steady) >= 20:
                return rows[:steady[19] + 1], steady[0]

        leader, split = wait("主设备在就绪后 60 秒未取得 20 个稳态脉冲", window, 90)
        last = leader[-1][0]
        wait(peer + " 未到达稳态窗口末尾", lambda: any(n == last for n, _ in self.pulses(peer, member_at)))
        member = [(n, at) for n, at in self.pulses(peer, member_at) if n <= last]
        self.consecutive("receiver", leader, "预热及稳态", 100)
        self.consecutive(peer, member, "预热及稳态", 100)
        if [n for n, _ in member] != [n for n, _ in leader]:
            raise AssertionError(f"{peer} 预热或稳态窗口的脉冲编号不一致：{member}, {leader}")

        diffs = [abs(a-b) / 1e6 for (_, a), (_, b) in zip(leader, member)]
        warm_peak = max(diffs[:split])
        result = f"receiver + {peer}，预热 #{first}–{leader[split-1][0]}，{split} 个脉冲，峰值={warm_peak:.3f} ms"
        print(result, flush=True)
        self.check(warm_peak <= 15, result + "，超过预热峰值阈值 15 ms")
        steady = sorted(diffs[split:])
        p95, peak = steady[math.ceil(.95 * len(steady))-1], steady[-1]
        result = (f"receiver + {peer}，稳态 #{leader[split][0]}–{last}，{len(steady)} 个脉冲，"
                  f"p95={p95:.3f} ms，峰值={peak:.3f} ms")
        print(result, flush=True)
        self.check(p95 <= limits[0] and peak <= limits[1], result + f"，超过稳态阈值 {limits} ms")

    def native_clock(self, player):
        self.run_compose("exec", "-T", player, "sh", "-c", "pidof nqptp >/dev/null && test -s /dev/shm/nqptp")
        logs = self.run_compose("logs", "--no-log-prefix", player)
        anchors = {line.split()[-1] for line in logs.splitlines() if "Start playing, with anchor clock" in line}
        masters = {line.split()[-1] for line in logs.splitlines() if "NQPTP master clock " in line}
        common = anchors & masters
        if not common:
            raise AssertionError(f"{player} 未确认原生 PTP 锚点，anchor={anchors}, nqptp={masters}")
        return common

    def transition(self, label, action):
        # 在操作前、后分别保留至少一个脉冲，捕捉操作期间停播或漏秒。
        before = time.monotonic_ns() - 2 * SECOND
        for key in ("receiver", "classic"):
            assert self.pulses(key, before), f"{label} 前 {key} 没有脉冲"
        action()
        end = time.monotonic_ns()
        for key in ("receiver", "classic"):
            wait(label + " 后 " + key + " 停播", lambda: len(self.pulses(key, end)) >= 3, 12)
            self.consecutive(key, self.pulses(key, before), label, 100)
        print(label + " 已检查其余两台的脉冲", flush=True)

    def run(self):
        self.join("member")
        start = time.monotonic_ns()
        self.command("play_tracks", track_ids=self.tracks[:1], start_index=0)
        try:
            self.measure("member", (1, 2), start)
            self.check(bool(self.native_clock("receiver") & self.native_clock("member")), "两台原生接收端选择不同的 PTP 主钟")
        except (AssertionError, TimeoutError) as e:
            self.check(False, str(e))
        self.command("pause")
        self.remove("member")
        self.join("classic")
        start = time.monotonic_ns()
        self.command("play_tracks", track_ids=self.tracks[1:], start_index=0)
        self.measure("classic", (5, 10), start)
        self.native_clock("receiver")
        classic_log = self.run_compose("logs", "--no-log-prefix", "classic")
        self.check("(Classic AirPlay) already has principal_conn" in classic_log and
                   "ANNOUNCE has completed" in classic_log, "classic 未确认 RAOP 播放会话")

        def join_active():
            since = time.monotonic_ns()
            self.join("member")
            wait("加入成员未出声", lambda: len(self.pulses("member", since)) >= 3)

        self.transition("播放中加入", join_active)
        self.transition("播放中移出", lambda: self.remove("member"))
        quiet = time.monotonic_ns()
        time.sleep(2)
        self.check(not self.pulses("member", quiet), "移出的成员仍在出声")
        self.transition("再次加入", join_active)
        # 重启会替换成员的网络命名空间，先完成旧接口的抓包。
        self.run_compose("stop", "-t", "3", "capture-member")
        print(self.run_compose("logs", "--no-log-prefix", "capture-member"), flush=True)
        capture_dir = Path(os.environ["AIRPLAY_CAPTURE_DIR"])
        member_capture = capture_dir / "member.pcap"
        member_capture.rename(capture_dir / "member-before-restart.pcap")
        member_capture.touch()
        member_capture.chmod(0o666)
        self.transition("杀掉接收端", lambda: self.run_compose("kill", "-s", "SIGKILL", "member"))

        def dropped():
            zone = next(z for z in api("GET", PLAYBACK)["zones"] if z["zone_id"] == self.devices["receiver"]["zone_id"])
            return any(m["device_id"] == self.devices["member"]["device_id"] and m["state"] in ("offline", "dropped")
                       for m in zone["group"]["members"])

        self.transition("成员掉线", lambda: wait("未回报成员掉线", dropped))
        def recover():
            self.run_compose("start", "member")
            self.run_compose("up", "-d", "--no-deps", "--force-recreate", "capture-member")
            wait("成员新接口抓包未就绪", lambda: "listening on eth0" in self.run_compose("logs", "capture-member"))
            device_id = self.devices["member"]["device_id"]
            wait("恢复的成员未重新上线", lambda: any(d["device_id"] == device_id and d["online"]
                                            for d in api("GET", PLAYBACK)["devices"]))

        recovery_start = time.monotonic_ns()
        self.transition("恢复接收端", recover)
        self.check(not self.pulses("member", recovery_start), "恢复的成员在重新开流前收到了旧曲脉冲")
        self.command("play_tracks", track_ids=self.tracks[:1], start_index=0)
        restarted = time.monotonic_ns()
        for key in NAMES:
            # 上一首已播逾四十秒；只认新曲开头的连续脉冲编号。
            def new_stream():
                numbers = [n for n, _ in self.pulses(key, restarted) if 0 <= n < 15]
                return any(numbers[i:i + 4] == list(range(n, n + 4)) for i, n in enumerate(numbers))

            wait("重新开流后未连续收到新曲：" + key, new_stream)
        print("下一次开流后三台均已收到新曲的连续脉冲", flush=True)
        if self.failures:
            raise AssertionError("；".join(self.failures))


if __name__ == "__main__":
    suite = Suite(Path(sys.argv[1]), sys.argv[2:])
    try:
        suite.run()
    finally:
        clock = api("GET", "/api/v1/admin/diagnostics/ptp")
        (Path(os.environ["AIRPLAY_CAPTURE_DIR"]) / "clock.json").write_text(json.dumps(clock))
