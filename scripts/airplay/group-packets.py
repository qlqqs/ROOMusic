"""从接收端 eth0 的 pcap 还原首发、重传包的出声提前量，与播放器的过期包逐一对应。"""

from collections import defaultdict
from dataclasses import dataclass
from datetime import datetime, timezone
import json
import math
from pathlib import Path
import re
import struct
import sys

RATE = 44100
SECOND = 1_000_000_000


@dataclass
class Audio:
    seq: int
    stamp: int
    arrival: int
    lead: int
    latency: int
    resend: bool
    first: bool


def packets(path):
    with path.open("rb") as stream:
        header = stream.read(24)
        formats = {b"\xd4\xc3\xb2\xa1": ("<", 1000), b"\xa1\xb2\xc3\xd4": (">", 1000),
                   b"\x4d\x3c\xb2\xa1": ("<", 1), b"\xa1\xb2\x3c\x4d": (">", 1)}
        order, fraction_ns = formats[header[:4]]
        if struct.unpack_from(order + "I", header, 20)[0] != 1:
            raise ValueError(f"{path}: 需要以太网接口")
        while record := stream.read(16):
            sec, frac, size, _ = struct.unpack(order + "IIII", record)
            frame = stream.read(size)
            if len(frame) != size:
                raise ValueError(f"{path}: 帧截断")
            if frame[12:14] == b"\x08\x00" and frame[23] == 17:
                start = 14 + (frame[14] & 15) * 4 + 8
                yield sec * SECOND + frac * fraction_ns, frame[start:]


def delta(stamp, base):
    return ((stamp - base + (1 << 31)) & 0xffffffff) - (1 << 31)


def utc(ns):
    dt = datetime.fromtimestamp(ns // SECOND, tz=timezone.utc)
    return dt.strftime("%H:%M:%S") + f".{ns % SECOND // 1000:06d}Z"


def ranges(rows):
    ranked = sorted(rows, key=lambda row: row.lead)
    return "，".join(f"{label}={ranked[max(0, math.ceil(q * len(rows)) - 1)].lead/1e6:.3f}"
                    for label, q in (("min", 0), ("p1", .01), ("p50", .5))) + " ms"


def read_audio(path, clock):
    anchor = None
    rows = []
    syncs = unknown = 0
    for arrival, data in packets(path):
        kind = data[1]
        if kind in (0xd4, 0xd7):
            base, network, current = struct.unpack_from("!IQI", data, 4)
            syncs += 1
            if kind == 0xd4:
                at = ((network >> 32) - 2208988800) * SECOND + ((network & 0xffffffff) * SECOND >> 32)
            else:
                gm = struct.unpack_from("!Q", data, 20)[0]
                if not (clock["available"] and clock["role"] == "master" and
                        gm == clock["clock_id"] == clock["grandmaster_id"] and clock["offset_ns"] == 0):
                    raise ValueError(f"{path}: PTP 主钟 {gm:x} 未与抓包的宿主机时间建立映射")
                at = network
            # 5.6.3 的两种实时模式都在同步包两戳差上加 11025 帧渲染延迟。
            latency = delta(current, base) + 11025
            anchor = current, at, latency
            continue
        resend = kind == 0xd6
        if resend:
            data = data[4:]
        if data[0] != 0x80 or data[1] & 0x7f != 96:
            continue
        if anchor is None:
            unknown += 1
            continue
        seq, stamp = struct.unpack_from("!HI", data, 2)
        current, at, latency = anchor
        planned = at + round((delta(stamp, current) + latency) * SECOND / RATE)
        rows.append(Audio(seq, stamp, arrival, planned - arrival, latency, resend, bool(data[1] & 0x80)))
    print(f"{path.name} 同步包 {syncs}，尚无锚点的音频包 {unknown}")
    if unknown or not rows:
        raise ValueError(f"{path}: 包提前量采集不完整")
    return rows


def report(player, rows, drops):
    originals = [row for row in rows if not row.resend]
    gaps = sum(not b.first and b.seq != (a.seq + 1) % 65536
               for a, b in zip(originals, originals[1:]))
    print(f"{player} 全部首发 {len(originals)} 包，{ranges(originals)}，"
          f"流内序号不连续 {gaps} 处，重传 {len(rows)-len(originals)} 包")
    groups = defaultdict(list)
    by_id = defaultdict(list)
    for row in rows:
        groups[row.latency, row.resend].append(row)
        by_id[row.seq, row.stamp].append(row)
    for (latency, resend), group in sorted(groups.items()):
        worst = min(group, key=lambda r: r.lead)
        print(f"  {'重传' if resend else '首发'}，同步包延迟 {latency/RATE*1000:.3f} ms，"
              f"{len(group)} 包，{ranges(group)}，最小值在 {utc(worst.arrival)}"
              f" seq={worst.seq} rtp={worst.stamp}")

    indices = {(r.seq, r.stamp): i for i, r in enumerate(originals)}
    matched = 0
    for line in drops:
        print(" ", line.strip())
        match = re.search(r"dropping-out-of-date packet (\d+) with timestamp (\d+)", line)
        if not match:
            continue
        key = tuple(map(int, match.groups()))
        for row in by_id[key]:
            print(f"    {'重传' if row.resend else '首发'}到达 {utc(row.arrival)}，"
                  f"计划 {utc(row.arrival + row.lead)}，提前 {row.lead/1e6:.3f} ms")
        if key in indices:
            matched += 1
            idx = indices[key]
            around = originals[max(0, idx-1):idx+2]
            print("    相邻首发包 " + "，".join(f"{r.seq}={r.lead/1e6:.3f} ms" for r in around))
    print(f"{player} 接收端记录过期 {len(drops)} 包，匹配到首发 {matched} 包")
    if matched != len(drops):
        print(f"{player} 有 {len(drops)-matched} 条接收端记录未匹配到首发包")


def main(folder):
    clock = json.loads((folder / "clock.json").read_text())
    for player in ("classic", "receiver", "member"):
        paths = sorted(folder.glob(f"{player}*.pcap"))
        rows = []
        for path in paths:
            rows.extend(read_audio(path, clock))
        rows.sort(key=lambda r: r.arrival)
        report(player, rows, (folder / f"{player}.drops").read_text().splitlines())


if __name__ == "__main__":
    main(Path(sys.argv[1]))
