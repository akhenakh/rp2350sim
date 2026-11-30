#!/bin/sh
# Benchmark rp2350-native-linux without touching the validation workspace.
# The workspace supplies the flash image and board file; everything this
# script writes goes under OUT (default /tmp/opencode/rp2350-native-linux-bench).
set -eu

ROOT=$(CDPATH= cd -- "$(dirname -- "$0")/.." && pwd)
WORKSPACE=${WORKSPACE:-"$ROOT/../rp2350-sim-linux"}
SIM=${SIM:-"$ROOT/rp2350sim"}
VIRTUAL_SECONDS=${VIRTUAL_SECONDS:-1}
WALL_TIMEOUT=${WALL_TIMEOUT:-3m}
OUT=${OUT:-/tmp/opencode/rp2350-native-linux-bench}

test -f "$WORKSPACE/artifacts/native-linux-flash.bin" || {
	echo "missing $WORKSPACE/artifacts/native-linux-flash.bin" >&2
	exit 1
}
mkdir -p "$OUT"
cp "$WORKSPACE/artifacts/native-linux-flash.bin" "$OUT/flash.bin"

(cd "$ROOT" && go build -o "$SIM" ./cmd/rp2350sim)

"$SIM" \
	-boards "$WORKSPACE/boards/native-linux.yaml" \
	-board native-linux \
	-flash "$OUT/flash.bin" \
	-seconds "$VIRTUAL_SECONDS" \
	-hang-cycles 0 \
	-wall-timeout "$WALL_TIMEOUT" \
	-log-format text \
	-summary-file "$OUT/run.json" \
	-cpuprofile "$OUT/cpu.prof" \
	>"$OUT/stdout.log" 2>"$OUT/stderr.log"

python3 - "$OUT/run.json" <<'PY'
import json, sys
j = json.load(open(sys.argv[1]))
cycles, wall = j["cycles"], j["wall_seconds"]
print(f"cycles={cycles} virtual_seconds={j['virtual_seconds']} wall_seconds={wall:.3f}")
print(f"speed={cycles / wall / 1e6:.2f} Mcycles/s ({cycles / wall / 150e6:.3f}x)")
PY

echo "profile: go tool pprof -top -nodecount=20 $OUT/cpu.prof"
