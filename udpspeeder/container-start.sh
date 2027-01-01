#!/bin/bash
# Runs inside the single udpspeeder container.
# Creates tmux session "udpspeeder" with windows T0..T7,
# each running a speederv2 server instance.
set -euo pipefail

SESSION=udpspeeder
SPEEDERV2=/usr/local/bin/speederv2
WG_TARGET=10.42.42.42:51820
MTU=1400
TMUX_CMD=(tmux -f /etc/tmux.conf)
STATS_DIR=/run/udpspeeder

# tier:listen_port:fec_a:fec_b
TIERS=(
  "T0:33820:1:0"
  "T1:33821:1:1"
  "T2:33822:1:5"
  "T3:33823:1:10"
  "T4:33824:1:20"
  "T5:33825:1:50"
  "T6:33826:1:100"
  "T7:33827:1:200"
)

mkdir -p "$STATS_DIR"

"${TMUX_CMD[@]}" kill-session -t "$SESSION" 2>/dev/null || true

add_window() {
  local name=$1 port=$2 fec=$3
  local cmd="exec ${SPEEDERV2} -s -l 0.0.0.0:${port} -r ${WG_TARGET} --mode 1 -f ${fec} --disable-obscure --disable-checksum --mtu ${MTU} --stats-file ${STATS_DIR}/${name}.json"
  if "${TMUX_CMD[@]}" has-session -t "$SESSION" 2>/dev/null; then
    "${TMUX_CMD[@]}" new-window -d -t "$SESSION" -n "$name" "$cmd"
  else
    "${TMUX_CMD[@]}" new-session -d -s "$SESSION" -n "$name" "$cmd"
  fi
  "${TMUX_CMD[@]}" set-option -w -t "${SESSION}:${name}" remain-on-exit on
  "${TMUX_CMD[@]}" set-option -w -t "${SESSION}:${name}" automatic-rename off
}

for entry in "${TIERS[@]}"; do
  IFS=: read -r name port fec_a fec_b <<<"$entry"
  add_window "$name" "$port" "${fec_a}:${fec_b}"
done


"${TMUX_CMD[@]}" select-window -t "${SESSION}:T0"

cleanup() {
  "${TMUX_CMD[@]}" kill-server 2>/dev/null || true
  exit 0
}
trap cleanup TERM INT

# Stay alive as the container's main process while the tmux session exists.
while "${TMUX_CMD[@]}" has-session -t "$SESSION" 2>/dev/null; do
  sleep 1
done
