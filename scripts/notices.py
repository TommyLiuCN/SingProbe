"""Collect a draft notice file for the default Linux amd64 builds, offline."""

import json
import os
from pathlib import Path
import re
import subprocess
import sys


ROOT = Path(__file__).resolve().parents[1]
GO_FILES = {
    "github.com/gorilla/websocket": ["LICENSE", "AUTHORS"],
    "github.com/mattn/go-sqlite3": ["LICENSE"],
    "golang.org/x/net": ["LICENSE", "PATENTS"],
    "golang.org/x/sys": ["LICENSE", "PATENTS"],
}
WEB_FILES = {
    "@fontsource-variable/inter": ["LICENSE"],
    "echarts": ["LICENSE", "NOTICE", "licenses/LICENSE-d3"],
    "lucide-react": ["LICENSE"],
    "react": ["LICENSE"],
    "react-dom": ["LICENSE"],
    "scheduler": ["LICENSE"],
    "tslib": ["LICENSE.txt", "CopyrightNotice.txt"],
    "zrender": ["LICENSE"],
    # The build injects preload helpers and runtime code.
    "vite": ["LICENSE.md"],
    "rolldown": ["LICENSE", "THIRD-PARTY-LICENSE"],
}
TYPE_ONLY = {"node_modules/@types/react", "node_modules/csstype"}


def go(*args, cgo="0"):
    env = dict(os.environ, GOPROXY="off", GOWORK="off", GOTOOLCHAIN="local",
               GOOS="linux", GOARCH="amd64", CGO_ENABLED=cgo)
    return subprocess.check_output(["go", *args], cwd=ROOT, env=env, encoding="utf-8")


def collect(component, directory, files):
    for filename in files:
        text = (directory / filename).read_text(encoding="utf-8")
        if not text.strip():
            raise ValueError(f"Empty notice: {component} {filename}")
        yield f"--- {component} | {filename} ---\n{text}"


def notices():
    yield "SingProbe | Linux amd64 | application dependencies only (draft)"
    root, version = go("env", "GOROOT", "GOVERSION").splitlines()
    yield from collect(version, Path(root), ["LICENSE", "PATENTS"])
    template = ("{{with .Module}}{{if not .Main}}{{.Path}}\t"
                "{{if not .Replace}}{{.Version}}{{end}}\t{{.Dir}}{{end}}{{end}}")
    for name, cgo, tags in [("singprobe", "1", ["-tags", "ui"]), ("singprobe-agent", "0", [])]:
        yield f"=== {name} ==="
        deps = go("list", "-deps", "-mod=readonly", "-buildvcs=false", *tags,
                  "-f", template, f"./cmd/{name}", cgo=cgo)
        for dep in sorted(set(deps.splitlines()) - {""}):
            module, version, directory = dep.split("\t")
            if module not in GO_FILES or not version or not directory:
                raise ValueError(f"Review Go module: {module}")
            yield from collect(f"{module} {version}", Path(directory), GO_FILES[module])
            if module == "github.com/mattn/go-sqlite3":
                header = (Path(directory) / "sqlite3-binding.h").read_text(encoding="utf-8")
                notice = header.partition("/*")[2].partition("*****")[0]
                sqlite = re.search(r'^#define SQLITE_VERSION\s+"([\d.]+)"', header, re.M)
                if not sqlite or "disclaims copyright" not in notice:
                    raise ValueError("Review bundled SQLite notice")
                yield f"SQLite {sqlite[1]} | sqlite3-binding.h\n{notice}"

    yield "=== singprobe | embedded web console ==="
    web = ROOT / "web"
    packages = json.loads((web / "package-lock.json").read_text(encoding="utf-8"))["packages"]
    for path, package in packages.items():
        if not path or package.get("dev") or path in TYPE_ONLY:
            continue
        if path.removeprefix("node_modules/") not in WEB_FILES:
            raise ValueError(f"Review web dependency: {path}")
    for name, files in WEB_FILES.items():
        path = f"node_modules/{name}"
        installed = json.loads((web / path / "package.json").read_text(encoding="utf-8"))
        version = packages[path]["version"]
        if installed["name"] != name or installed["version"] != version:
            raise ValueError(f"Installed package differs from lockfile: {name}")
        yield from collect(f"{name} {version}", web / path, files)


if __name__ == "__main__":
    try:
        output = "\n\n".join(notices()) + "\n"
    except (KeyError, OSError, ValueError, subprocess.CalledProcessError) as exc:
        sys.exit(f"Cannot collect notices: {exc}")
    sys.stdout.buffer.write(output.encode("utf-8"))
