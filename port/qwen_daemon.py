#!/usr/bin/env python3
"""Runs one prompt as a fresh session on the local qwen serve daemon, so it shows in the Web Shell.

Usage: qwen_daemon.py <name> <approval mode> <timeout seconds> <log file>  (prompt on stdin)
Exit codes: 0 finished, 124 timed out (prompt cancelled), 3 daemon unreachable (caller falls back).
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


def main():
    name, mode, limit, log = sys.argv[1], sys.argv[2], int(sys.argv[3]), sys.argv[4]
    prompt = sys.stdin.read()
    try:
        s = call("POST", "/session", {"cwd": CWD, "sessionScope": "thread"})
    except Exception as e:
        print("daemon unreachable: %s" % e, file=sys.stderr)
        return 3
    sid = s["sessionId"]
    with open(log + ".session", "w") as f:
        f.write(sid + "\n")
    try:
        call("PATCH", "/session/%s/metadata" % sid, {"displayName": "port: " + name})
    except Exception:
        pass
    call("POST", "/session/%s/approval-mode" % sid, {"mode": mode})
    call("POST", "/session/%s/prompt" % sid, {"prompt": [{"type": "text", "text": prompt}]}, timeout=120)
    start, errors = time.time(), 0
    while True:
        time.sleep(15)
        try:
            st = call("GET", "/session/%s/status" % sid)
            errors = 0
        except Exception:
            errors += 1
            if errors > 20:  # daemon gone for 5 minutes
                return 3
            continue
        write_log(sid, log)
        if not st.get("hasActivePrompt") and not st.get("pendingPromptCount"):
            write_log(sid, log)
            return 1 if st.get("hasTurnError") else 0
        if time.time() - start > limit:
            try:
                call("POST", "/session/%s/cancel" % sid, {})
            except Exception:
                pass
            write_log(sid, log)
            return 124


if __name__ == "__main__":
    sys.exit(main())
