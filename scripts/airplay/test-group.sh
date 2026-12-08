#!/usr/bin/env bash
set -euo pipefail
fixtures=$(cd "$(dirname "${BASH_SOURCE[0]}")" && pwd)
export AIRPLAY_TEST_DIR="$AIRPLAY_WORK/group" AIRPLAY_TEST_MODE=airplay2 AIRPLAY_TEST_NAME=ROOMusic-Group-Leader
export AIRPLAY_CAPTURE_DIR="${AIRPLAY_CAPTURE_DIR:-$AIRPLAY_TEST_DIR/capture}"
project=$1
compose=(docker compose --env-file /dev/null -p "$project" -f "$fixtures/compose.yaml" -f "$fixtures/clock.yaml" -f "$fixtures/group.yaml")
mkdir -p "$AIRPLAY_TEST_DIR/music" "$AIRPLAY_CAPTURE_DIR"
chmod a+x "$AIRPLAY_CAPTURE_DIR"
for player in receiver member classic; do
  install -m 0666 /dev/null "$AIRPLAY_CAPTURE_DIR/$player.pcap"
done
# 两首曲子都从零开始编号，第二首用于验证下一次开流时恢复成员。
for i in 1 2; do
  "$AIRPLAY_FFMPEG" -v error -nostdin -f lavfi \
    -i "aevalsrc='0.7*lt(mod(n,44100),44.1*(8+floor(n/44100)))':s=44100:d=210" \
    -ac 2 -c:a flac -sample_fmt s16 -metadata album=Group -metadata artist=ROOMusic \
    -metadata "track=$i" -metadata "title=Pulse $i" "$AIRPLAY_TEST_DIR/music/$i.flac"
done
touch -d '3 minutes ago' "$AIRPLAY_TEST_DIR"/music/*.flac
cat > "$AIRPLAY_TEST_DIR/receiver.conf" <<'CONF'
general = { audio_backend_buffer_desired_length_in_seconds = 0.2; };
pipe = { name = "/tmp/roomusic-audio"; output_rate = 44100; output_format = "S16_LE"; };
sessioncontrol = { allow_session_interruption = "yes"; };
CONF
clocks=()
cleanup() {
  local status=$?
  trap - EXIT INT TERM
  if (( status != 0 )); then
    "${compose[@]}" logs --no-color app | rg 'airplay\.output|group\.member|render\.failed' | tail -25 >&2 || true
  fi
  "${compose[@]}" down -v --remove-orphans --timeout 2 >&2 || status=1
  for pid in "${clocks[@]}"; do kill "$pid" 2>/dev/null || true; wait "$pid" 2>/dev/null || true; done
  exit "$status"
}
trap cleanup EXIT
trap 'exit 130' INT
trap 'exit 143' TERM
for player in receiver member classic; do
  fifo="$AIRPLAY_TEST_DIR/$player.fifo"
  if [[ $player == receiver ]]; then fifo="$AIRPLAY_TEST_DIR/audio.fifo"; fi
  mkfifo -m 0666 "$fifo"
  python3 -B "$fixtures/group-clock.py" "$fifo" "$AIRPLAY_TEST_DIR/$player.pulses" &
  clocks+=("$!")
done
"${compose[@]}" up -d receiver member classic app ptp
export AIRPLAY_SENDER_IP
AIRPLAY_SENDER_IP=$("${compose[@]}" exec -T app hostname -i | awk '{print $1}')
captures=(capture-receiver capture-member capture-classic)
"${compose[@]}" up -d --no-deps "${captures[@]}"
for service in "${captures[@]}"; do
  for _ in {1..50}; do
    if [[ $("${compose[@]}" logs "$service") == *"listening on eth0"* ]]; then break; fi
    sleep .1
  done
  "${compose[@]}" logs "$service" | grep 'listening on eth0'
done

status=0
python3 -Bu "$fixtures/group-playback.py" "$AIRPLAY_TEST_DIR" "${compose[@]}" || status=$?
"${compose[@]}" stop -t 3 "${captures[@]}"
"${compose[@]}" logs --no-log-prefix "${captures[@]}" | grep -E 'packets (captured|dropped by kernel)'
"${compose[@]}" exec -T app wget -qO- http://127.0.0.1:55440/status > "$AIRPLAY_CAPTURE_DIR/clock.json"
for player in receiver member classic; do
  cp "$AIRPLAY_TEST_DIR/$player.pulses" "$AIRPLAY_CAPTURE_DIR/$player.pulses"
  "${compose[@]}" logs --timestamps --no-log-prefix "$player" 2>&1 | awk '/dropping-out-of-date packet/' > "$AIRPLAY_CAPTURE_DIR/$player.drops"
done
python3 -Bu "$fixtures/group-packets.py" "$AIRPLAY_CAPTURE_DIR" || status=1
exit "$status"
