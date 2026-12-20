#!/usr/bin/env bash
# Unattended loop for the Go port. Runs on the PC with no other machine involved.
# Order: the first runnable task in port/tasks, otherwise the next package inventory, otherwise idle.
# All state is in port/done, port/parked, port/state and git, so the loop can be killed at any point.
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
export PATH="$HOME/sdk/go/bin:$HOME/sdk/node/bin:$HOME/go/bin:$HOME/.laravel/bin:$PATH"
MODEL_URL="${MODEL_URL:-http://127.0.0.1:8090/v1/models}"
MAX_ATTEMPTS="${MAX_ATTEMPTS:-3}"
MAX_INTERVENTIONS="${MAX_INTERVENTIONS:-2}"
TASK_TIMEOUT="${TASK_TIMEOUT:-90m}"
TASK_TIMEOUT_S="${TASK_TIMEOUT_S:-5400}"
GATE_TIMEOUT="${GATE_TIMEOUT:-30m}"
HEADINGS=("Summary" "Routes" "Models" "Migrations" "Services" "Events, listeners, jobs, commands, schedule" "Cross-package dependencies" "Third-party libraries" "Config, settings, permissions, translations" "Tests" "Proposed task split" "Unknowns")
mkdir -p port/logs port/state port/www port/done port/parked port/superseded

log() { echo "$(date -Is) $*" >> port/logs/loop.log; }
num() { cat "$1" 2>/dev/null || echo 0; }

wait_for_model() {
  local d=30
  until curl -sf -m 8 "$MODEL_URL" >/dev/null; do
    echo "waiting for the model" > port/state/current
    log "model not answering, retry in ${d}s"
    sleep "$d"; d=$(( d * 2 > 1800 ? 1800 : d * 2 ))
  done
}

run_qwen() { # prompt, approval mode, log base, max turns
  # Preferred: a session on the local qwen serve daemon, visible in the Web Shell.
  local rc
  echo "$3.log" > port/state/current.log
  printf '%s' "$1" | python3 port/qwen_daemon.py "$(basename "$3")" "$2" "$TASK_TIMEOUT_S" "$3.log" 2> "$3.err"; rc=$?
  [ "$rc" -ne 3 ] && return "$rc"
  log "daemon unreachable, running $3 headless"
  echo "$3.jsonl" > port/state/current.log
  timeout "$TASK_TIMEOUT" qwen -p "$1" --approval-mode "$2" --max-session-turns "$4" -o stream-json > "$3.jsonl" 2>> "$3.err" < /dev/null
}

# ---------- inventories ----------
inv_missing() { # prints what an inventory lacks; empty output means valid
  local f="port/packages/$1/inventory.md" h
  [ -f "$f" ] || { echo "file not written"; return; }
  for h in "${HEADINGS[@]}"; do grep -qF "## $h" "$f" || echo "section '## $h'"; done
  grep -q '^INVENTORY-COMPLETE' "$f" || echo "final line INVENTORY-COMPLETE"
}

next_inventory() {
  local p
  while read -r p; do
    [ -z "$p" ] && continue
    [ -z "$(inv_missing "$p")" ] && continue
    [ "$(num "port/state/inv.$p.attempts")" -ge "$MAX_ATTEMPTS" ] && continue
    echo "$p"; return
  done < port/packages.txt
}

run_inventory() {
  local pkg="$1" a files prompt m rc
  a=$(( $(num "port/state/inv.$pkg.attempts") + 1 )); echo "$a" > "port/state/inv.$pkg.attempts"
  echo "inventory of $pkg, attempt $a" > port/state/current
  mkdir -p "port/packages/$pkg"
  files=$(cd "api/packages/$pkg" && find . -name '*.php' -not -path './vendor/*' -print0 | xargs -0 wc -l | sort -k2)
  prompt="$(sed "s/{{PKG}}/$pkg/g" port/prompts/inventory.md)

PHP files of the package with line counts:
$files"
  if [ "$a" -gt 1 ]; then
    prompt="$prompt

A previous attempt did not pass validation. Missing: $(inv_missing "$pkg" | tr '\n' ';'). If the inventory file exists, read it and complete it instead of starting over."
  fi
  log "start inventory $pkg attempt $a"
  run_qwen "$prompt" auto-edit "port/logs/inv.$pkg.$a" 80; rc=$?
  m=$(inv_missing "$pkg")
  if [ -z "$m" ]; then
    log "done inventory $pkg (rc $rc)"
    git add "port/packages/$pkg" && git commit -q -m "docs(port): inventory of $pkg" || log "commit failed for inventory $pkg"
  else
    log "invalid inventory $pkg attempt $a (rc $rc): $(echo "$m" | tr '\n' ';')"
    [ "$a" -ge "$MAX_ATTEMPTS" ] && { echo "inventory of $pkg: failed $a times. Missing: $(echo "$m" | tr '\n' ';')" > "port/parked/inv.$pkg"; log "parked inventory $pkg"; }
  fi
}

# ---------- tasks ----------
hdr() { sed '/^---$/q' "$1" | grep -m1 "^$2:" | sed "s/^$2:[[:space:]]*//"; }
body() { sed '1,/^---$/d' "$1"; }

needs_ok() { # every task file whose name starts with a needed id must be done
  local n f any
  for n in $(hdr "$1" needs); do
    if [ "$n" = "@inventories" ]; then [ -z "$(next_inventory)" ] || return 1; continue; fi
    case "$n" in inv:*) [ -z "$(inv_missing "${n#inv:}")" ] || return 1; continue;; esac
    any=0
    for f in port/tasks/"$n"*.md; do
      [ -e "$f" ] || continue
      any=1; [ -e "port/done/$(basename "$f" .md)" ] || return 1
    done
    [ "$any" = 1 ] || return 1
  done
  return 0
}

next_task() {
  local f id
  for f in port/tasks/*.md; do
    [ -e "$f" ] || continue
    id=$(basename "$f" .md)
    [ -e "port/done/$id" ] && continue
    [ -e "port/parked/$id" ] && continue
    needs_ok "$f" || continue
    echo "$id"; return
  done
}

park() { # id, reason
  echo "$2" > "port/parked/$1"
  git stash push -u -q -m "parked $1" -- api-go 2>/dev/null
  git add port/parked port/tasks port/superseded 2>/dev/null; git commit -q -m "chore(port): park $1" 2>/dev/null
  log "parked $1: $2"
}

supervise() { # id, last gate log
  local id="$1" gatelog="$2" n prompt d
  n=$(( $(num "port/state/$id.interventions") + 1 ))
  if [ "$n" -gt "$MAX_INTERVENTIONS" ]; then park "$id" "gate still failing after $MAX_INTERVENTIONS supervisor interventions"; return; fi
  echo "$n" > "port/state/$id.interventions"
  echo "supervisor on $id, intervention $n" > port/state/current
  rm -f "port/state/$id.decision"
  prompt="$(sed "s/{{ID}}/$id/g" port/prompts/supervisor.md)

## The task file (port/tasks/$id.md)
$(cat "port/tasks/$id.md")

## Output of the failing gate (tail)
$(tail -n 150 "$gatelog" 2>/dev/null | cut -c1-400)

## Files changed in the working tree
$(git status --short | head -60)"
  log "supervisor on $id, intervention $n"
  run_qwen "$prompt" auto-edit "port/logs/$id.sup$n" 60
  d=$(head -1 "port/state/$id.decision" 2>/dev/null | awk '{print tolower($1)}')
  case "$d" in
    retry)
      echo 0 > "port/state/$id.attempts"; log "supervisor: retry $id with a hint" ;;
    split)
      if ls port/tasks/"$id"[a-z]-*.md >/dev/null 2>&1; then
        git mv -k "port/tasks/$id.md" port/superseded/ 2>/dev/null || mv "port/tasks/$id.md" port/superseded/
        git add port/tasks port/superseded; git commit -q -m "chore(port): split $id"; log "supervisor: split $id"
      else park "$id" "supervisor chose split but wrote no task files"; fi ;;
    *)
      park "$id" "supervisor: $(cat "port/state/$id.decision" 2>/dev/null | head -5 | tr '\n' ' ')" ;;
  esac
}

run_task() {
  local id="$1" f="port/tasks/$1.md" a gate mode prompt last rc grc msg
  a=$(( $(num "port/state/$id.attempts") + 1 )); echo "$a" > "port/state/$id.attempts"
  echo "task $id, attempt $a" > port/state/current
  gate=$(hdr "$f" gate); [ -z "$gate" ] && gate="port/gates/go.sh"
  mode=$(hdr "$f" mode); [ -z "$mode" ] && mode="yolo"
  prompt="$(cat port/prompts/preamble.md)

# Task $id

$(body "$f")

## Gate
After you finish, the loop runs this command from the repository root and accepts the task only if it exits 0. Run it yourself before you stop:
$gate"
  [ -f "port/tasks/$id.hint" ] && prompt="$prompt

## Hint from the supervisor
$(cat "port/tasks/$id.hint")"
  last="port/logs/$id.$(( a - 1 )).gate"
  if [ "$a" -gt 1 ] && [ -f "$last" ]; then
    prompt="$prompt

## Previous attempt
The previous attempt failed the gate. Your earlier changes are still in the working tree: fix them, do not start over. Gate output (tail):
$(tail -n 120 "$last" | cut -c1-400)"
  fi
  log "start task $id attempt $a"
  run_qwen "$prompt" "$mode" "port/logs/$id.$a" 150; rc=$?
  timeout "$GATE_TIMEOUT" bash -c "$gate" > "port/logs/$id.$a.gate" 2>&1; grc=$?
  if [ "$grc" -eq 0 ]; then
    date -Is > "port/done/$id"
    msg=$(hdr "$f" commit); [ -z "$msg" ] && msg="feat(port): $id"
    git add -A && git commit -q -m "$msg" || log "commit failed for $id"
    log "done task $id (qwen rc $rc)"
  else
    log "gate failed for $id attempt $a (qwen rc $rc, gate rc $grc)"
    [ "$a" -ge "$MAX_ATTEMPTS" ] && supervise "$id" "port/logs/$id.$a.gate"
  fi
}

log "loop started"
while true; do
  wait_for_model
  id=$(next_task)
  if [ -n "$id" ]; then run_task "$id"; continue; fi
  pkg=$(next_inventory)
  if [ -n "$pkg" ]; then run_inventory "$pkg"; continue; fi
  echo "idle: nothing runnable (see parked)" > port/state/current
  sleep 300
done
