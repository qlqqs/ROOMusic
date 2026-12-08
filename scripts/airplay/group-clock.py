"""以固定采样率消费 shairport-sync 的双声道 S16_LE，并记录脉冲首帧的计划出声时刻。"""

import fcntl
import select
import struct
import sys
import time

RATE = 44100
SECOND = 1_000_000_000


def capture(pipe, events):
    try:
        fcntl.fcntl(pipe, fcntl.F_SETPIPE_SZ, 1 << 20)
    except OSError as error:
        print(f"{pipe.name}: 申请 1 MiB FIFO 失败：{error}", flush=True)
    size = fcntl.fcntl(pipe, fcntl.F_GETPIPE_SZ)
    print(f"{pipe.name}: FIFO 实际容量 {size} 字节", flush=True)
    start = time.monotonic_ns()
    frames = pulse_frames = pulse_at = late_ns = 0
    while True:
        first = start + round(frames * SECOND / RATE)
        wait = first - time.monotonic_ns()
        if wait > 0:
            time.sleep(wait / SECOND)
        ready = select.select([pipe], [], [], 0)[0]
        before = time.monotonic_ns()
        data = pipe.read(64 * 4)
        if not data:
            return
        now = time.monotonic_ns()
        # 与 SlimProto 计时器一致，只让确实在空管道等待的时间推迟播放头。
        if not ready:
            late_ns += now - before
        late_ns = min(late_ns, max(0, now - first))
        if late_ns > 5_000_000:
            print(f"{pipe.name}: 单调时钟 {now} ns，FIFO 欠供推迟 {late_ns} ns", flush=True)
            start += late_ns
            late_ns = 0
        count = len(data) // 4
        late_ns = max(0, late_ns - round(count * SECOND / RATE))
        for index, (left, _) in enumerate(struct.iter_unpack("<hh", data)):
            if left > 4000:
                if not pulse_frames:
                    pulse_at = start + round((frames + index) * SECOND / RATE)
                pulse_frames += 1
            elif pulse_frames:
                # 每秒的脉宽递增 1 ms，按内容编号配对，整秒错位也能检出。
                number = round(pulse_frames * 1000 / RATE) - 8
                events.write(f"{number} {pulse_at}\n")
                pulse_frames = 0
        frames += count


with open(sys.argv[2], "w", buffering=1) as events:
    while True:
        with open(sys.argv[1], "rb", buffering=0) as pipe:
            capture(pipe, events)
