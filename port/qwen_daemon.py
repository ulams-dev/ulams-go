#!/usr/bin/env python3
"""Drives sessions on the local qwen serve daemon, so they show in the Web Shell.

Usage:
  qwen_daemon.py start <name> <approval mode>   prompt on stdin; prints the session id, does not wait
  qwen_daemon.py state <session id>             prints active, idle, error, gone or unreachable
  qwen_daemon.py cancel <session id>
  qwen_daemon.py close <session id>             cancel, then delete the session, so its scheduled
                                                wakeups cannot start work again later
  qwen_daemon.py log <session id> <file>        writes the transcript as text
Exit code 3 means the daemon is unreachable.
The bearer token comes from QWEN_SERVER_TOKEN or ~/.config/qwen-serve.env and is never printed.
"""
import json, os, sys, time, urllib.request, urllib.error

URL = os.environ.get("QWEN_DAEMON_URL", "http://127.0.0.1:4172")
CWD = os.path.dirname(os.path.dirname(os.path.abspath(__file__)))


def token():
    t = os.environ.get("QWEN_SERVER_TOKEN")
    if t:
        return t
    try:
        for line in open(os.path.expanduser("~/.config/qwen-serve.env")):
            if line.startswith("QWEN_SERVER_TOKEN="):
                return line.split("=", 1)[1].strip()
    except OSError:
        pass
    return ""


TOKEN = token()


def call(method, path, body=None, timeout=30):
    data = None if body is None else json.dumps(body).encode()
    req = urllib.request.Request(URL + path, data=data, method=method)
    req.add_header("Authorization", "Bearer " + TOKEN)
    req.add_header("Content-Type", "application/json")
    with urllib.request.urlopen(req, timeout=timeout) as r:
        raw = r.read()
        return json.loads(raw) if raw else {}


def render(ev):
    d = ev.get("data", {})
    kind = d.get("sessionUpdate", ev.get("type", "?"))
    c = d.get("content")
    if isinstance(c, dict) and c.get("type") == "text":
        return "%s: %s" % (kind, " ".join(c.get("text", "").split()))
    if kind in ("tool_call", "tool_call_update"):
        return "%s: %s %s" % (kind, d.get("title", ""), d.get("status", ""))
    return "%s: %s" % (kind, json.dumps(d)[:300])


def write_log(sid, path):
    try:
        events = call("GET", "/session/%s/transcript" % sid, timeout=60).get("events", [])
    except Exception:
        return
    lines, buf, last = [], [], None
    for ev in events:  # merge streamed chunks of the same kind into one line
        line = render(ev)
        kind = line.split(":", 1)[0]
        if kind == last and kind.endswith("_chunk"):
            buf[-1] += line.split(":", 1)[1]
        else:
            buf.append(line)
        last = kind
    lines = [l[:2000] for l in buf]
    tmp = path + ".tmp"
    with open(tmp, "w") as f:
        f.write("\n".join(lines) + "\n")
    os.replace(tmp, path)


def start(name, mode, prompt):
    s = call("POST", "/session", {"cwd": CWD, "sessionScope": "thread"})
    sid = s["sessionId"]
    try:
        call("PATCH", "/session/%s/metadata" % sid, {"displayName": "port: " + name})
    except Exception:
        pass
    call("POST", "/session/%s/approval-mode" % sid, {"mode": mode})
    call("POST", "/session/%s/prompt" % sid, {"prompt": [{"type": "text", "text": prompt}]}, timeout=120)
    return sid


def state(sid):
    try:
        st = call("GET", "/session/%s/status" % sid)
    except urllib.error.HTTPError as e:
        return "gone" if e.code in (400, 404) else "unreachable"
    except Exception:
        return "unreachable"
    # A subagent can keep running in the background after the orchestrator's own turn ended;
    # such a session is still at work and must not be taken for an idle one.
    if (st.get("hasActivePrompt") or st.get("pendingPromptCount")
            or st.get("hasRunningBackgroundTasks")
            or st.get("activeWorkState", "idle") not in ("idle", None)):
        return "active"
    return "error" if st.get("hasTurnError") else "idle"


def close(sid):
    # A cancelled session stays alive in the daemon, and a loop wakeup it scheduled can start a
    # second worker next to the next orchestrator's. Deleting it drops those wakeups. A session
    # that is already gone counts as closed.
    for method, path, body in (("POST", "/session/%s/cancel" % sid, {}), ("DELETE", "/session/%s" % sid, None)):
        try:
            call(method, path, body)
        except urllib.error.HTTPError as e:
            if e.code != 404:
                raise


def main():
    cmd, args = sys.argv[1], sys.argv[2:]
    try:
        if cmd == "start":
            print(start(args[0], args[1], sys.stdin.read()))
        elif cmd == "state":
            print(state(args[0]))
        elif cmd == "cancel":
            call("POST", "/session/%s/cancel" % args[0], {})
        elif cmd == "close":
            close(args[0])
        elif cmd == "log":
            write_log(args[0], args[1])
        else:
            print(__doc__, file=sys.stderr)
            return 2
    except (urllib.error.URLError, OSError, KeyError) as e:
        print("daemon unreachable: %s" % e, file=sys.stderr)
        return 3
    return 0


if __name__ == "__main__":
    sys.exit(main())
