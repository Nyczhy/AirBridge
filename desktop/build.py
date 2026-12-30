"""Build the Windows x64 GUI and current-user installer from Windows or Linux."""

import argparse
import hashlib
import ipaddress
import os
import shutil
import struct
import subprocess
import tempfile
from pathlib import Path

ROOT = Path(__file__).resolve().parents[1]
OUT = ROOT / "dist"
APP = OUT / "desktop" / "AirBridge.exe"
SETUP = OUT / "AirBridge-1.2.0-Setup-x64.exe"


def run(*args, env=None):
    subprocess.run(args, cwd=ROOT, env=env, check=True)


def check_gui(path):
    data = path.read_bytes()
    pe = struct.unpack_from("<I", data, 0x3C)[0]
    machine = struct.unpack_from("<H", data, pe + 4)[0]
    subsystem = struct.unpack_from("<H", data, pe + 24 + 68)[0]
    if data[pe : pe + 4] != b"PE\0\0" or machine != 0x8664 or subsystem != 2:
        raise ValueError(f"{path} is not a Windows x64 GUI executable")
    print(hashlib.sha256(data).hexdigest(), path.name)


def main():
    parser = argparse.ArgumentParser(description=__doc__)
    parser.add_argument("--first-ip", type=ipaddress.IPv4Address)
    args = parser.parse_args()
    flags = "-s -w -H=windowsgui"
    if args.first_ip:
        if not any(
            args.first_ip in ipaddress.ip_network(net)
            for net in ("10.0.0.0/8", "172.16.0.0/12", "192.168.0.0/16")
        ):
            parser.error("--first-ip must be an RFC 1918 address")
        flags += f" -X main.initialLAN={args.first_ip}"

    winres = shutil.which("go-winres")
    nsis = shutil.which("makensis")
    if not winres or not nsis:
        parser.error("Add go-winres and makensis to PATH. See README.md.")
    APP.parent.mkdir(parents=True, exist_ok=True)
    run("go", "mod", "download")
    run("go", "mod", "verify")
    run("go", "test", "./...")
    env = dict(os.environ, GOOS="windows", GOARCH="amd64", CGO_ENABLED="0")
    run("go", "vet", "-tags", "desktop", "./...", env=env)
    with tempfile.NamedTemporaryFile(
        dir=ROOT, prefix="rsrc_", suffix="_windows_amd64.syso", delete=False
    ) as f:
        res = Path(f.name)
    try:
        run(
            winres,
            "make",
            "--in",
            "desktop/winres.json",
            "--arch",
            "amd64",
            "--out",
            res.name,
            "--no-suffix",
        )
        run(
            "go",
            "build",
            "-tags",
            "desktop",
            "-trimpath",
            "-buildvcs=false",
            "-ldflags",
            flags,
            "-o",
            APP,
            ".",
            env=env,
        )
    finally:
        res.unlink(missing_ok=True)
    check_gui(APP)
    with (APP.parent / "ThirdPartyNotices.txt").open("wb") as notices:
        for path in sorted((ROOT / "licenses").glob("*.txt")):
            notices.write(f"\n--- {path.stem} ---\n\n".encode())
            notices.write(path.read_bytes() + b"\n")
    opt = "/" if os.name == "nt" else "-"
    run(nsis, opt + "INPUTCHARSET", "UTF8", "desktop/AirBridge.nsi")
    check_gui(SETUP)


if __name__ == "__main__":
    main()
