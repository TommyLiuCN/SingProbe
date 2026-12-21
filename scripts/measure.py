"""Local Linux process measurements. Run after make build, without a live server."""

import ctypes
import http.client
import json
import math
import os
import secrets
import socket
import sqlite3
import subprocess
import time
from contextlib import closing, contextmanager
from pathlib import Path
from statistics import median
from tempfile import TemporaryDirectory

BIN = Path(__file__).resolve().parents[1] / "bin"
HOST = "127.0.0.1"
IDLE_SECONDS = 60
ROUNDS = 30


@contextmanager
def service(folder, name, *args, **settings):
    # No inherited SP_* options, proxy settings or credentials.
    env = {"HOME": str(folder), "TMPDIR": str(folder), **settings}
    proc = subprocess.Popen([BIN / name, *args], cwd=folder, env=env)
    try:
        yield proc.pid
    finally:
        proc.terminate()
        try:
            proc.wait(timeout=15)
        except subprocess.TimeoutExpired:
            proc.kill()
            proc.wait()
            raise
        if proc.returncode:
            raise RuntimeError(f"{name} exited with status {proc.returncode}")


class LocalAPI:
    def __init__(self):
        with socket.socket() as sock:
            sock.bind((HOST, 0))
            self.addr = f"{HOST}:{sock.getsockname()[1]}"
        self.http = http.client.HTTPConnection(self.addr, timeout=60)
        self.headers = {"Origin": "http://" + self.addr, "Content-Type": "application/json"}

    def request(self, path, data=None):
        start = time.perf_counter()
        if data is None:
            self.http.request("GET", path, headers=self.headers)
        else:
            self.http.request("POST", path, json.dumps(data), self.headers)
        response = self.http.getresponse()
        body = response.read()
        ms = (time.perf_counter() - start) * 1000
        if response.status not in (200, 201, 204):
            raise RuntimeError(f"{path} returned HTTP {response.status}")
        if cookie := response.getheader("Set-Cookie"):
            self.headers["Cookie"] = cookie.split(";", 1)[0]
        return json.loads(body) if body else None, ms


@contextmanager
def controller(folder, demo, timings):
    api = LocalAPI()
    args = ["-addr", api.addr, "-db", "probe.db"]
    if demo:
        args.append("-demo")
    else:
        (folder / "password").write_text(secrets.token_urlsafe(32))
    settings = {} if demo else {"SP_ADMIN_PASSWORD_FILE": "password"}
    start = time.perf_counter()
    with service(folder, "singprobe", *args, **settings) as pid, closing(api.http):
        while True:
            try:
                health, _ = api.request("/healthz")
                break
            except ConnectionRefusedError:
                api.http.close()
                if time.perf_counter() - start > 60:
                    raise
                time.sleep(0.002)
        timings.append(round((time.perf_counter() - start) * 1000, 2))
        if health != {"status": "ok"} or api.request("/api/v1/session")[0]["demo"] != demo:
            raise RuntimeError("unexpected instance")
        yield pid, api


def cpu_clock(pid):
    # Linux per-process CPU clock includes every thread, even for nearly idle probes.
    clock = ctypes.c_int()
    error = ctypes.CDLL(None).clock_getcpuclockid(pid, ctypes.byref(clock))
    if error:
        raise OSError(error, os.strerror(error))
    return clock.value


def rss(pid):
    fields = {}
    for line in Path(f"/proc/{pid}/status").read_text().splitlines():
        if line.startswith(("VmRSS:", "VmHWM:")):
            key, value, _ = line.split()
            fields[key[:-1]] = int(value)
    return fields


@contextmanager
def usage(**processes):
    clocks = {key: cpu_clock(pid) for key, pid in processes.items()}
    initial = {key: time.clock_gettime(clock) for key, clock in clocks.items()}
    start = time.perf_counter()
    yield
    elapsed = time.perf_counter() - start
    for key, pid in processes.items():
        cpu = time.clock_gettime(clocks[key]) - initial[key]
        print(key, f"{elapsed:.2f}s, CPU {cpu * 1000:.2f} ms, {cpu / elapsed:.4%}", rss(pid))


def sizes(folder):
    return {f.name: f.stat().st_size for f in folder.glob("probe.db*") if f.suffix != ".key"}


def probe(folder, pid, api):
    api.request("/api/v1/login", {"password": (folder / "password").read_text()})
    if api.request("/api/v1/targets")[0] or api.request("/api/v1/nodes")[0]:
        raise RuntimeError("expected empty database")
    saved, _ = api.request("/api/v1/nodes", {"name": "local", "price": 0, "billing_months": 1})
    (folder / "token").write_text(saved["token"])
    start = time.perf_counter()
    with service(folder, "singprobe-agent", SP_AGENT_SERVER="http://" + api.addr,
                 SP_AGENT_TOKEN_FILE="token", SP_AGENT_ALLOW="") as agent:
        while not (node := api.request("/api/v1/nodes")[0][0])["online"]:
            if time.perf_counter() - start > 20:
                raise RuntimeError("no heartbeat")
            time.sleep(0.01)
        print("first heartbeat ms", round((time.perf_counter() - start) * 1000, 2))
        with usage(controller=pid, agent=agent):
            time.sleep(IDLE_SECONDS)
        last = api.request("/api/v1/nodes")[0][0]
        if not last["online"] or last["last_seen"] <= node["last_seen"]:
            raise RuntimeError("heartbeat did not advance")
        print("heartbeat span s", last["last_seen"] - node["last_seen"])


def queries(pid, api):
    end = int(time.time())
    times = {days: [] for days in (1, 7, 30)}

    def request(days):
        start = end - days * 86400
        data, ms = api.request("/api/v1/analysis?target_id=1&bandwidth_target_id=2"
                               f"&from={start}&to={end}")
        if (not data["demo"] or data["from"] != start or data["to"] != end
                or len(data["nodes"]) != 3 or any(
                    n["summary"][k] is None for n in data["nodes"] for k in ("availability", "avg_mbps"))):
            raise RuntimeError("invalid demo report")
        return ms

    for days in times:
        request(days)
    with usage(queries=pid):
        for _ in range(ROUNDS):
            for days in times:
                times[days].append(request(days))
    for days, values in times.items():
        p95 = sorted(values)[math.ceil(0.95 * len(values)) - 1]
        print(f"{days}d n={len(values)} p50={median(values):.2f} p95={p95:.2f} ms")


def measure(demo):
    starts, restarts = [], []
    for trial in range(3):
        with TemporaryDirectory(prefix="singprobe-") as tmp:
            folder = Path(tmp)
            with controller(folder, demo, starts) as (pid, _):
                if trial == 2:
                    print("ready", sizes(folder), rss(pid))
            with controller(folder, demo, restarts) as (pid, api):
                if trial == 2:
                    with usage(idle=pid):
                        time.sleep(IDLE_SECONDS)
                    if demo:
                        queries(pid, api)
                    else:
                        probe(folder, pid, api)
                    print("live", sizes(folder))
            if trial == 2:
                print("closed", sizes(folder))
                with closing(sqlite3.connect((folder / "probe.db").as_uri() + "?mode=ro", uri=True)) as db:
                    counts = {t: db.execute(f"SELECT count(*) FROM {t}").fetchone()[0]
                              for t in ("nodes", "targets", "samples", "hourly")}
                    print(counts)
                    if not demo and (counts["samples"] or counts["targets"]):
                        raise RuntimeError("unexpected measurements")
    print("new ms", starts, "restart ms", restarts)


if __name__ == "__main__":
    os.umask(0o077)
    for demo_mode in (False, True):
        print("demo" if demo_mode else "production")
        measure(demo_mode)
