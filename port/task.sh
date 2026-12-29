#!/usr/bin/env bash
# Commands for the Qwen orchestrator. Every command prints a few lines only, so its context stays small.
#   task.sh next            -> "WORK <id>", "HANDOFF" or "IDLE"
#   task.sh prepare <id>    -> writes the worker prompt, prints its path
#   task.sh finish <id>     -> runs the gate; "PASS", "RETRY", "SUPERVISE <prompt path>" or "PARKED"
#   task.sh decide <id>     -> applies the supervisor decision; "RETRY", "SPLIT" or "PARKED"
# <id> is a task id from port/tasks or inv:<package>. Work items are numbered, gates decide, git is done here.
set -u
ROOT="$(cd "$(dirname "$0")/.." && pwd)"; cd "$ROOT"
. port/lib.sh
HANDOFF_AFTER="${HANDOFF_AFTER:-12}"

prompt_file() { echo "port/state/prompts/${1/:/.}.md"; }

cmd_next() {
  local w
  w=$(next_work)
  [ -z "$w" ] && { echo "idle: nothing runnable (see parked)" > port/state/current; echo IDLE; return; }
  if [ "$(num port/state/orch.count)" -ge "$HANDOFF_AFTER" ]; then echo HANDOFF; return; fi
  echo "WORK $w"
}

prepare_inventory() {
  local pkg="$1" a files out
  a=$(( $(num "port/state/inv.$pkg.attempts") + 1 )); echo "$a" > "port/state/inv.$pkg.attempts"
  echo "inventory of $pkg, attempt $a" > port/state/current
  mkdir -p "port/packages/$pkg"
  files=$(cd "api/packages/$pkg" && find . -name '*.php' -not -path './vendor/*' -print0 | xargs -0 wc -l | sort -k2)
  out=$(prompt_file "inv:$pkg")
  { sed "s/{{PKG}}/$pkg/g" port/prompts/inventory.md
    printf '\nPHP files of the package with line counts:\n%s\n' "$files"
    if [ "$a" -gt 1 ]; then
      printf '\nA previous attempt did not pass validation. Missing: %s. If the inventory file exists, read it and complete it instead of starting over.\n' "$(inv_missing "$pkg" | tr '\n' ';')"
    fi
  } > "$out"
  log "start inventory $pkg attempt $a"
  echo "$out"
}

prepare_task() {
  local id="$1" f="port/tasks/$1.md" a gate out last
  [ -f "$f" ] || { echo "ERROR no task file $f"; exit 1; }
  a=$(num "port/state/$id.attempts")
  # The watchdog cancels a work item that stalls or runs too long, so finish never runs and
  # the gate never escalates. After MAX_ATTEMPTS such interruptions, hand the task to the
  # supervisor here instead; finish then applies its decision.
  if [ "$a" -ge "$MAX_ATTEMPTS" ] && [ ! -f "port/logs/$id.$a.gate" ]; then
    escalate_interrupted "$id" "$a"; return
  fi
  a=$(( a + 1 )); echo "$a" > "port/state/$id.attempts"
  echo "task $id, attempt $a" > port/state/current
  gate=$(hdr "$f" gate); [ -z "$gate" ] && gate="port/gates/go.sh"
  out=$(prompt_file "$id")
  last="port/logs/$id.$(( a - 1 )).gate"
  { cat port/prompts/preamble.md
    printf '\n# Task %s\n\n' "$id"; body "$f"
    printf '\n## Gate\nAfter you finish, the orchestrator runs this command from the repository root and accepts the task only if it exits 0. Run it yourself before you stop:\n%s\n' "$gate"
    if [ -f "port/tasks/$id.hint" ]; then printf '\n## Hint from the supervisor\n'; cat "port/tasks/$id.hint"; fi
    if [ "$a" -gt 1 ] && [ -f "$last" ]; then
      printf '\n## Previous attempt\nThe previous attempt failed the gate. Your earlier changes are still in the working tree: fix them, do not start over. Gate output (tail):\n'
      tail -n 120 "$last" | cut -c1-400
    elif [ "$a" -gt 1 ]; then
      printf '\n## Previous attempt\nThe previous attempt was interrupted before the gate ran. Its changes are still in the working tree: check them with git status and continue.\n'
    fi
  } > "$out"
  log "start task $id attempt $a"
  echo "$out"
}

cmd_prepare() {
  echo $(( $(num port/state/orch.count) + 1 )) > port/state/orch.count
  date -Is > port/state/item.started   # the watchdog limits the time per work item from here
  case "$1" in inv:*) prepare_inventory "${1#inv:}";; *) prepare_task "$1";; esac
}

finish_inventory() {
  local pkg="$1" a m
  a=$(num "port/state/inv.$pkg.attempts")
  m=$(inv_missing "$pkg")
  if [ -z "$m" ]; then
    git add "port/packages/$pkg" && git commit -q -m "docs(port): inventory of $pkg" || log "commit failed for inventory $pkg"
    log "done inventory $pkg"; echo PASS; return
  fi
  log "invalid inventory $pkg attempt $a: $(echo "$m" | tr '\n' ';')"
  if [ "$a" -ge "$MAX_ATTEMPTS" ]; then
    echo "inventory of $pkg: failed $a times. Missing: $(echo "$m" | tr '\n' ';')" > "port/parked/inv.$pkg"
    log "parked inventory $pkg"; echo PARKED
  else
    echo "RETRY missing: $(echo "$m" | tr '\n' ';' | cut -c1-200)"
  fi
}

supervisor_prompt() { # id, gate log; prints the prompt path
  local id="$1" out="port/state/prompts/$1.sup.md"
  { sed "s/{{ID}}/$id/g" port/prompts/supervisor.md
    printf '\n## The task file (port/tasks/%s.md)\n' "$id"; cat "port/tasks/$id.md"
    printf '\n## Output of the failing gate (tail)\n'; tail -n 150 "$2" 2>/dev/null | cut -c1-400
    printf '\n## Files changed in the working tree\n'; git status --short | head -60
  } > "$out"
  echo "$out"
}

escalate_interrupted() { # id, attempts; prints the supervisor prompt path
  local id="$1" a="$2" n note="port/logs/$1.interrupted"
  n=$(( $(num "port/state/$id.interventions") + 1 ))
  if [ "$n" -gt "$MAX_INTERVENTIONS" ]; then
    park "$id" "interrupted $a times after $MAX_INTERVENTIONS supervisor interventions"
    echo "port/state/prompts/parked-noop.md"; echo "The task was parked. Reply DONE." > port/state/prompts/parked-noop.md
    echo parked > "port/state/$id.supmode"; return
  fi
  echo "$n" > "port/state/$id.interventions"
  rm -f "port/state/$id.decision"
  { echo "No gate output: the watchdog cancelled all $a attempts of this task before the gate ran,"
    echo "because no file changed for 45 minutes or one attempt ran for 3 hours. The usual cause is a"
    echo "task too large for one attempt (prefer split), or a command that hangs, such as a test that"
    echo "never returns (then retry with a hint naming it). Watchdog lines for this task:"
    grep -a -e "$id" -e "stopped: no file change" port/logs/loop.log | tail -n 20; } > "$note"
  echo supervise > "port/state/$id.supmode"
  echo "supervisor on $id, intervention $n (interrupted)" > port/state/current
  log "supervisor on $id, intervention $n, after $a interrupted attempts"
  supervisor_prompt "$id" "$note"
}

finish_task() {
  local id="$1" f="port/tasks/$1.md" a gate glog grc msg n
  # A task can be finished twice (worker and orchestrator both call finish). Once done, stay done.
  if [ -f "port/done/$id" ]; then echo PASS; return; fi
  if [ -f "port/state/$id.supmode" ]; then
    local m; m=$(cat "port/state/$id.supmode"); rm -f "port/state/$id.supmode"
    [ "$m" = parked ] && { echo PARKED; return; }
    case "$(cmd_decide "$id")" in
      SPLIT) echo "RETRY the task was split into smaller tasks" ;;
      RETRY) echo "RETRY with a supervisor hint" ;;
      *) echo PARKED ;;
    esac
    return
  fi
  a=$(num "port/state/$id.attempts")
  gate=$(hdr "$f" gate); [ -z "$gate" ] && gate="port/gates/go.sh"
  glog="port/logs/$id.$a.gate"
  echo "gate of $id, attempt $a" > port/state/current
  timeout "$GATE_TIMEOUT" bash -c "$gate" > "$glog" 2>&1; grc=$?
  if [ "$grc" -eq 0 ]; then
    date -Is > "port/done/$id"
    msg=$(hdr "$f" commit); [ -z "$msg" ] && msg="feat(port): $id"
    git add -A && git commit -q -m "$msg" || log "commit failed for $id"
    log "done task $id"; echo PASS; return
  fi
  log "gate failed for $id attempt $a (rc $grc)"
  if [ "$a" -lt "$MAX_ATTEMPTS" ]; then echo "RETRY gate rc $grc, log $glog"; return; fi
  n=$(( $(num "port/state/$id.interventions") + 1 ))
  if [ "$n" -gt "$MAX_INTERVENTIONS" ]; then park "$id" "gate still failing after $MAX_INTERVENTIONS supervisor interventions"; echo PARKED; return; fi
  echo "$n" > "port/state/$id.interventions"
  rm -f "port/state/$id.decision"
  echo "supervisor on $id, intervention $n" > port/state/current
  log "supervisor on $id, intervention $n"
  echo "SUPERVISE $(supervisor_prompt "$id" "$glog")"
}

cmd_finish() {
  case "$1" in inv:*) finish_inventory "${1#inv:}";; *) finish_task "$1";; esac
}

cmd_decide() {
  local id="$1" d
  d=$(head -1 "port/state/$id.decision" 2>/dev/null | awk '{print tolower($1)}')
  case "$d" in
    retry)
      echo 0 > "port/state/$id.attempts"; log "supervisor: retry $id with a hint"; echo RETRY ;;
    split)
      if ls port/tasks/"$id"[a-z]-*.md >/dev/null 2>&1; then
        git mv -k "port/tasks/$id.md" port/superseded/ 2>/dev/null || mv "port/tasks/$id.md" port/superseded/
        git add port/tasks port/superseded; git commit -q -m "chore(port): split $id"; log "supervisor: split $id"; echo SPLIT
      else park "$id" "supervisor chose split but wrote no task files"; echo PARKED; fi ;;
    *)
      park "$id" "supervisor: $(head -5 "port/state/$id.decision" 2>/dev/null | tr '\n' ' ')"; echo PARKED ;;
  esac
}

case "${1:-}" in
  next) cmd_next ;;
  peek) next_work ;;
  prepare) cmd_prepare "$2" ;;
  finish) cmd_finish "$2" ;;
  decide) cmd_decide "$2" ;;
  *) echo "usage: task.sh next|peek|prepare <id>|finish <id>|decide <id>"; exit 2 ;;
esac
