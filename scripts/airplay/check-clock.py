"""播放期间对照管理员诊断接口与接收端 nqptp 的共享时钟。"""

from pathlib import Path
import struct
import sys
import time


def check_receiver(api, peer):
    shared_clock = Path("/dev/shm/nqptp")
    deadline = time.monotonic() + 15
    previous = None
    stable_since = None
    while time.monotonic() < deadline:
        data = shared_clock.read_bytes()
        if len(data) != 88 or int.from_bytes(data[:2], sys.byteorder) != 11:
            raise ValueError(f"nqptp 共享区大小或版本不符：{len(data)}, {data[:2].hex()}")
        main, secondary = struct.unpack_from("=Q32xQ", data, 8)
        peer_clock = api("GET", "/api/v1/admin/diagnostics/ptp?peer=" + peer)
        now = time.monotonic()
        if main and main == secondary and data[8:48] == data[48:88] and peer_clock["available"] and peer_clock["grandmaster_id"] == main:
            if stable_since is None or previous != main:
                stable_since = now
            elif now - stable_since >= 2:
                print(f"PTP 选钟一致：{main:016x}，角色 {peer_clock['role']}，稳定 {now - stable_since:.2f} 秒")
                return
        else:
            stable_since = None
        previous = main
        time.sleep(.1)
    raise TimeoutError(f"接收端与发送端未能稳定选中同一主时钟：{main:016x}、{secondary:016x}、{peer_clock}")
