#!/usr/bin/env bash
# Watchdog for the Go port. The orchestrator is a Qwen session on the local daemon (visible in the
# Web Shell as "port: orchestrator N"); it hands work to the port-worker subagent through port/task.sh.
# This script only keeps one orchestrator alive: it starts a new one when the last one stopped
# (HANDOFF, error, crash), when no file changed for STALL_S seconds, or when one work item ran
# longer than MAX_ITEM_S. All state is in files and git,
# so a new orchestrator continues where the old one stopped.
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
. port/lib.sh
STALL_S="${STALL_S:-2700}"            # no file changed for 45 min: the worker is stuck
MAX_ITEM_S="${MAX_ITEM_S:-18000}"     # one work item may take at most 5 hours (a review gate alone can take 2.5)
NOWRITE_S="${NOWRITE_S:-5400}"       # 90 min without a repo change, transcript aside: the worker only reads
HEADLESS_TIMEOUT="${HEADLESS_TIMEOUT:-5h}"
D="python3 port/qwen_daemon.py"

wait_for_model() {
  local d=30
  until curl -sf -m 8 "$MODEL_URL" >/dev/null; do
    echo "waiting for the model" > port/state/current
    log "model not answering, retry in ${d}s"
    sleep "$d"; d=$(( d * 2 > 1800 ? 1800 : d * 2 ))
  done
}

age() { echo $(( $(date +%s) - $(stat -c %Y "$1" 2>/dev/null || echo 0) )); }

# A Go test binary or `go test` is running: a gate or the full suite takes longer than NOWRITE_S as the
# port grows, and it changes no repo file while it runs. The watchdog stamps port/state/tests.seen each
# minute it sees one, and the no-repo-change clock counts from that stamp too, so the build and vet steps
# between two test runs do not look like an idle worker. STALL_S and MAX_ITEM_S still apply.
testing() { pgrep -f -- 'go test |\.test -test\.' >/dev/null; }

# Seconds since the last change by the worker or a gate. The watchdog's own files do not count.
idle_age() {
  local t
  # The worker's own transcript counts too: it grows with every model turn, so a worker that
  # reads and plans for a long time is not taken for a stalled one. A hung command (a test that
  # never returns) still stops both the transcript and the files.
  # port/state/item.started counts too: a new orchestrator gets the full STALL_S from its own
  # start, even when the last change is hours old (after a pause or a restart).
  t=$(find api-go port/packages port/tasks port/logs port/done port/parked port/state/item.started \
        "$HOME/.qwen/projects/-home-gaming-ulams/subagents" -type f \
        ! -name 'orch.*' ! -name 'watchdog.err' ! -name 'loop.log' -printf '%T@\n' 2>/dev/null | sort -n | tail -1)
  echo $(( $(date +%s) - ${t%.*} ))
}

# Seconds since the last change in the repository, not counting the worker's transcript. A
# worker that keeps reading and planning without writing anything shows up here and not in
# idle_age.
code_age() {
  local t
  t=$(find api-go port/packages port/tasks port/logs port/done port/parked -type f \
        ! -name 'orch.*' ! -name 'watchdog.err' ! -name 'loop.log' -printf '%T@\n' 2>/dev/null | sort -n | tail -1)
  echo $(( $(date +%s) - ${t%.*} ))
}

start_orchestrator() {
  local n sid
  n=$(( $(num port/state/orch.n) + 1 )); echo "$n" > port/state/orch.n
  echo 0 > port/state/orch.count
  date -Is > port/state/item.started
  if sid=$($D start "orchestrator $n" yolo < port/prompts/orchestrator.md 2>> port/logs/watchdog.err); then
    echo "$sid" > port/state/orch.session
    echo "port/logs/orch.$n.log" > port/state/current.log
    log "orchestrator $n started (session $sid)"
    return 0
  fi
  log "daemon unreachable, running orchestrator $n headless"
  echo "port/logs/orch.$n.jsonl" > port/state/current.log
  rm -f port/state/orch.session
  timeout "$HEADLESS_TIMEOUT" qwen -p "$(cat port/prompts/orchestrator.md)" --approval-mode yolo -o stream-json \
    > "port/logs/orch.$n.jsonl" 2>> port/logs/watchdog.err < /dev/null
  log "headless orchestrator $n exited ($?)"
}

log "watchdog started"
while true; do
  wait_for_model
  sid=$(cat port/state/orch.session 2>/dev/null)
  n=$(num port/state/orch.n)
  st=none; [ -n "$sid" ] && st=$($D state "$sid")
  case "$st" in
    active)
      $D log "$sid" "port/logs/orch.$n.log"
      testing && touch port/state/tests.seen
      ia=$(idle_age); ca=$(code_age); wa=$(age port/state/item.started)
      ta=$(age port/state/tests.seen); [ "$ta" -lt "$ca" ] && ca=$ta
      if [ "$ia" -gt "$STALL_S" ] || [ "$wa" -gt "$MAX_ITEM_S" ] \
         || { [ "$ca" -gt "$NOWRITE_S" ] && [ "$wa" -gt "$NOWRITE_S" ]; }; then
        log "orchestrator $n stopped: no file change for ${ia}s, no repo change for ${ca}s, work item running ${wa}s; cancelling"
        $D close "$sid"; sleep 10
        start_orchestrator
      fi
      sleep 60 ;;
    unreachable)
      sleep 60
      [ "$($D state "$sid")" = unreachable ] && { log "daemon unreachable"; start_orchestrator; } ;;
    *) # none, idle, error, gone
      # Cancel before letting go: a session dropped without a cancel can wake up later and run a
      # second worker next to the new orchestrator's.
      [ -n "$sid" ] && { $D log "$sid" "port/logs/orch.$n.log"; log "orchestrator $n is $st"; $D close "$sid" 2>/dev/null || true; rm -f port/state/orch.session; }
      if [ -z "$(next_work)" ]; then
        echo "idle: nothing runnable (see parked)" > port/state/current
        sleep 300
      else
        # An orchestrator that ended without starting any work item gets a pause, so a broken
        # environment does not spin up a new session every minute.
        [ -n "$sid" ] && [ "$(num port/state/orch.count)" = 0 ] && { log "orchestrator $n did no work, pausing"; sleep 300; }
        start_orchestrator; sleep 60
      fi ;;
  esac
done
