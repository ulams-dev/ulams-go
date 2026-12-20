#!/usr/bin/env bash
# Starts (or restarts) the tmux session "port": the loop, the status page and the Qwen Code daemon.
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
export PATH="$HOME/sdk/go/bin:$HOME/sdk/node/bin:$HOME/go/bin:$HOME/.laravel/bin:$PATH"
tmux kill-session -t port 2>/dev/null
tmux new-session -d -s port -n loop "while true; do port/run.sh; sleep 5; done"
tmux new-window -t port -n status "while true; do python3 port/status.py; sleep 15; done"
tmux new-window -t port -n www "mkdir -p port/www && python3 -m http.server 4171 --bind 127.0.0.1 -d port/www"
tmux new-window -t port -n serve "qwen serve --hostname 127.0.0.1 --port 4172 --require-auth --workspace $ROOT"
tmux list-windows -t port
# Publishes finished work. Pushes only when HEAD moved; a failed push is retried on the next round.
tmux new-window -t port -n push "while true; do h=\$(git rev-parse HEAD); if [ \"\$h\" != \"\$(cat port/state/pushed 2>/dev/null)\" ] && git push -q go HEAD:main 2>> port/logs/push.log; then echo \$h > port/state/pushed; fi; sleep 120; done"
