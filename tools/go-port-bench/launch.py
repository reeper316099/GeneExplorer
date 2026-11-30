"""Launch an app N times; measure time to window, time until startup CPU work settles, and memory."""
import json, os, signal, subprocess, sys, time, statistics

HERE = os.path.dirname(os.path.abspath(__file__))  # winup binary: swiftc -O winup.swift -o winup (in this folder)

def ps_table():
    out = subprocess.run(["ps", "-axo", "pid=,ppid=,time=,rss=,comm="], capture_output=True, text=True).stdout
    rows = {}
    for line in out.splitlines():
        parts = line.split(None, 4)
        if len(parts) < 5: continue
        pid, ppid, t, rss, comm = parts
        m, s = t.split(":")[-2:]
        h = t.split(":")[0] if t.count(":") == 2 else 0
        rows[int(pid)] = dict(ppid=int(ppid), cpu=int(h) * 3600 + int(m) * 60 + float(s), rss=int(rss) * 1024, comm=comm)
    return rows

def webkit(rows):
    return {p for p, r in rows.items() if "com.apple.WebKit" in r["comm"]}

def tree(rows, root, extra):
    pids, frontier = {root}, [root]
    while frontier:
        p = frontier.pop()
        for c, r in rows.items():
            if r["ppid"] == p and c not in pids:
                pids.add(c); frontier.append(c)
    return {p for p in pids | extra if p in rows}

def footprint(pids):
    out = os.path.join(HERE, "fp.json")
    args = ["footprint", "-f", "bytes", "-j", out]
    for p in pids: args += ["-p", str(p)]
    subprocess.run(args, capture_output=True)
    try:
        data = json.load(open(out))
        return sum(proc.get("footprint", 0) for proc in data.get("processes", []))
    except Exception as e:
        return None

def run_once(binary):
    before = webkit(ps_table())
    t0 = time.monotonic()
    app = subprocess.Popen([binary], stdout=subprocess.DEVNULL, stderr=subprocess.DEVNULL)
    t1 = time.monotonic()
    win = subprocess.run([os.path.join(HERE, "winup"), str(app.pid)], capture_output=True, text=True).stdout.strip()
    window_ms = None if win == "timeout" else int(win) + (t1 - t0) * 1000
    # settle: total CPU of the app's processes below 2% for 1 s
    last_cpu, quiet_since, settle_ms = None, None, None
    while time.monotonic() - t0 < 30:
        rows = ps_table()
        pids = tree(rows, app.pid, webkit(rows) - before)
        cpu = sum(rows[p]["cpu"] for p in pids)
        now = time.monotonic()
        if last_cpu is not None:
            if cpu - last_cpu < 0.005:
                quiet_since = quiet_since or now - 0.25
                if now - quiet_since >= 1.0:
                    settle_ms = (quiet_since - t0) * 1000
                    break
            else:
                quiet_since = None
        last_cpu = cpu
        time.sleep(0.25)
    time.sleep(3)
    rows = ps_table()
    pids = tree(rows, app.pid, webkit(rows) - before)
    rss = sum(rows[p]["rss"] for p in pids)
    fp = footprint(pids)
    names = sorted(rows[p]["comm"].split("/")[-1] for p in pids)
    app.send_signal(signal.SIGTERM)
    try: app.wait(10)
    except subprocess.TimeoutExpired: app.kill()
    time.sleep(2)
    for p in pids:
        try: os.kill(p, signal.SIGKILL)
        except ProcessLookupError: pass
    return dict(window_ms=window_ms, settle_ms=settle_ms, rss_mb=rss / 1e6, footprint_mb=(fp or 0) / 1e6, processes=len(pids), names=names)

if __name__ == "__main__":
    binary, n = sys.argv[1], int(sys.argv[2])
    runs = [run_once(binary) for _ in range(n)]
    print(json.dumps(runs))
