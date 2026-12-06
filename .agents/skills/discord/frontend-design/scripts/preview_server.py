#!/usr/bin/env python3
"""Process-group isolated preview server and WCAG contrast verifier for frontend workflows."""
import json, os, shutil, signal, socket, subprocess, sys, tempfile, time, urllib.request

STATE_FILE = "/tmp/aerial-preview-servers.json"

def load_state():
    if not os.path.exists(STATE_FILE):
        return {}
    try:
        with open(STATE_FILE, "r", encoding="utf-8") as f:
            data = json.load(f)
    except Exception:
        return {}
    alive = {}
    for port, info in data.items():
        try:
            os.killpg(int(info["pgid"]), 0)
            alive[port] = info
        except OSError:
            pass
    save_state(alive)
    return alive

def save_state(state):
    tmp = f"{STATE_FILE}.{os.getpid()}.tmp"
    with open(tmp, "w", encoding="utf-8") as f:
        json.dump(state, f, indent=2)
    os.replace(tmp, STATE_FILE)

def pick_port(preferred=0):
    try:
        with socket.socket(socket.AF_INET, socket.SOCK_STREAM) as s:
            s.setsockopt(socket.SOL_SOCKET, socket.SO_REUSEADDR, 1)
            s.bind(("127.0.0.1", preferred))
            return s.getsockname()[1]
    except OSError as e:
        sys.exit(f"Error: port {preferred} is unavailable: {e}")

def flag_val(args, flag, default):
    if flag not in args:
        return default
    idx = args.index(flag) + 1
    if idx >= len(args):
        sys.exit(f"Error: {flag} requires a value")
    return args[idx]

def kill_pgid(pgid):
    try:
        os.killpg(pgid, signal.SIGTERM)
        for _ in range(20):
            os.killpg(pgid, 0)
            time.sleep(0.05)
        os.killpg(pgid, signal.SIGKILL)
    except OSError:
        pass

def cmd_serve(args):
    if not args or args[0].startswith("-"):
        sys.exit("Usage: preview_server.py serve <path> [--port <port>]")
    target = os.path.abspath(args[0])
    if not os.path.exists(target):
        sys.exit(f"Error: path does not exist: {target}")
    raw_port = flag_val(args, "--port", None)
    if raw_port is not None and str(raw_port) in load_state():
        cmd_stop([str(raw_port)])
    port = pick_port(int(raw_port) if raw_port is not None else 0)
    work_dir, url_suffix = (os.path.dirname(target), "/" + os.path.basename(target)) if os.path.isfile(target) else (target, "")
    if os.path.isfile(os.path.join(work_dir, "package.json")) and shutil.which("npm"):
        cmd = ["npm", "run", "dev", "--", "--host", "127.0.0.1", "--port", str(port), "--strictPort"]
    else:
        cmd = [sys.executable, "-m", "http.server", str(port), "--bind", "127.0.0.1", "--directory", work_dir]
    log_path = f"/tmp/aerial-preview-{port}.log"
    with open(log_path, "wb") as log_fh:
        proc = subprocess.Popen(cmd, cwd=work_dir, stdout=log_fh, stderr=subprocess.STDOUT, start_new_session=True)
    url, deadline = f"http://127.0.0.1:{port}{url_suffix}", time.monotonic() + 15.0
    while time.monotonic() < deadline:
        if proc.poll() is not None:
            sys.exit(f"Error: server exited early (code {proc.returncode}). See {log_path}")
        try:
            with urllib.request.urlopen(url, timeout=1.0) as resp:
                if 200 <= resp.status < 400 and proc.poll() is None:
                    state = load_state()
                    state[str(port)] = {"port": port, "pid": proc.pid, "pgid": proc.pid, "url": url, "path": target}
                    save_state(state)
                    print(url)
                    return
        except Exception:
            time.sleep(0.05)
    kill_pgid(proc.pid)
    sys.exit(f"Error: timed out waiting for {url} to respond. See {log_path}")

def cmd_stop(args):
    if not args:
        sys.exit("Usage: preview_server.py stop <port|--all>")
    state = load_state()
    for key in (list(state.keys()) if args[0] == "--all" else [str(args[0])]):
        info = state.pop(key, None)
        if info:
            kill_pgid(int(info["pgid"]))
            print(f"Stopped preview server on port {key} (pgid {info['pgid']})", file=sys.stderr)
    save_state(state)

def cmd_contrast(args):
    if len(args) < 2:
        sys.exit("Usage: preview_server.py contrast <fg_hex> <bg_hex> [--min 4.5]")
    min_ratio = float(flag_val(args, "--min", 4.5))
    def lum(h):
        s = h.strip().lstrip("#")
        s = "".join(c * 2 for c in s) if len(s) == 3 else s
        if len(s) != 6 or any(c not in "0123456789abcdefABCDEF" for c in s):
            sys.exit(f"Error: invalid hex color: {h}")
        c = [int(s[i:i+2], 16) / 255.0 for i in (0, 2, 4)]
        c = [v / 12.92 if v <= 0.03928 else ((v + 0.055) / 1.055) ** 2.4 for v in c]
        return 0.2126 * c[0] + 0.7152 * c[1] + 0.0722 * c[2]
    l1, l2 = sorted([lum(args[0]), lum(args[1])], reverse=True)
    ratio = (l1 + 0.05) / (l2 + 0.05)
    print(f"{'PASS' if ratio >= min_ratio else 'FAIL'}: contrast {ratio:.2f}:1 (min {min_ratio:.2f}:1) for {args[0]} on {args[1]}")
    if ratio < min_ratio:
        sys.exit(1)

def cmd_selftest():
    with tempfile.TemporaryDirectory() as tmp:
        html = os.path.join(tmp, "index.html")
        with open(html, "w", encoding="utf-8") as f:
            f.write("<!doctype html><title>ok</title><h1>preview-ok</h1>")
        port = pick_port()
        cmd_serve([html, "--port", str(port)])
        cmd_serve([html, "--port", str(port)])
        assert str(port) in load_state()
        cmd_stop([str(port)])
        assert str(port) not in load_state()
    cmd_contrast(["#DBDEE1", "#1E1F22", "--min", "4.5"])
    cmd_contrast(["#9D4EDD", "#1E1F22", "--min", "3.0"])
    print("selftest: PASS", file=sys.stderr)

if __name__ == "__main__":
    sub = sys.argv[1] if len(sys.argv) > 1 else ""
    dispatch = {"serve": lambda: cmd_serve(sys.argv[2:]), "stop": lambda: cmd_stop(sys.argv[2:]), "list": lambda: print(json.dumps(load_state(), indent=2)), "contrast": lambda: cmd_contrast(sys.argv[2:]), "selftest": cmd_selftest}
    if sub not in dispatch:
        sys.exit("Usage: preview_server.py <serve|stop|list|contrast|selftest> [args]")
    dispatch[sub]()
