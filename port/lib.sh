# Shared helpers for port/task.sh and port/run.sh. Source it from the repository root.
export PATH="$HOME/sdk/go/bin:$HOME/sdk/node/bin:$HOME/go/bin:$HOME/.laravel/bin:$PATH"
MODEL_URL="${MODEL_URL:-http://127.0.0.1:8090/v1/models}"
MAX_ATTEMPTS="${MAX_ATTEMPTS:-3}"
MAX_INTERVENTIONS="${MAX_INTERVENTIONS:-2}"
GATE_TIMEOUT="${GATE_TIMEOUT:-100m}"
HEADINGS=("Summary" "Routes" "Models" "Migrations" "Services" "Events, listeners, jobs, commands, schedule" "Cross-package dependencies" "Third-party libraries" "Config, settings, permissions, translations" "Tests" "Proposed task split" "Unknowns")
mkdir -p port/logs port/state/prompts port/www port/done port/parked port/superseded

log() { echo "$(date -Is) $*" >> port/logs/loop.log; }
num() { cat "$1" 2>/dev/null || echo 0; }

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
    [ -e "port/parked/inv.$p" ] && continue
    echo "$p"; return
  done < port/packages.txt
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

next_work() { # task id, inv:<pkg>, or nothing
  local id pkg
  id=$(next_task); [ -n "$id" ] && { echo "$id"; return; }
  pkg=$(next_inventory); [ -n "$pkg" ] && echo "inv:$pkg"
}

park() { # id, reason
  echo "$2" > "port/parked/$1"
  git stash push -u -q -m "parked $1" -- api-go 2>/dev/null
  git add port/parked port/tasks port/superseded 2>/dev/null; git commit -q -m "chore(port): park $1" 2>/dev/null
  log "parked $1: $2"
}
