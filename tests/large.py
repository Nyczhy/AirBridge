"""TLS streaming and process-kill recovery test. Requires OpenSSL and private IPv4."""

import argparse
import hashlib
import http.client
import json
import os
import re
import ssl
import subprocess
import tempfile
from pathlib import Path
from urllib.parse import urlsplit

parser = argparse.ArgumentParser()
parser.add_argument("binary", type=Path)
parser.add_argument("--ip", required=True)
parser.add_argument("--port", default="18766")
parser.add_argument("--mib", type=int, default=256)
args = parser.parse_args()
size = args.mib * 1024 * 1024 + 37
assert args.mib >= 8
peaks = []


def launch():
    global proc
    proc = subprocess.Popen(
        [
            str(args.binary.resolve()),
            "-no-open",
            "-data",
            folder,
            "-ip",
            args.ip,
            "-port",
            args.port,
            "-cert",
            str(cert),
            "-key",
            str(key),
        ],
        stdout=subprocess.PIPE,
        env=dict(os.environ, HOME=folder),
        text=True,
    )
    for line in proc.stdout:
        if line.startswith("LAN:"):
            addr = line.split()[-1]
            assert addr.startswith("https:")
        if line.startswith("Host only"):
            url, secret = line.split()[-1].split("/#host=")
            host = Client(url)
            host.call("POST", "login", {"secret": secret})
            return host, addr
    raise RuntimeError("startup failure")


def stop():
    if Path(f"/proc/{proc.pid}/status").exists():
        status = Path(f"/proc/{proc.pid}/status").read_text()
        peaks.append(int(re.search(r"VmHWM:\s+(\d+)", status)[1]))
    proc.kill()
    proc.wait()


class Client:
    cookie = None

    def __init__(self, url):
        self.url = url
        self.tls = urlsplit(url).scheme == "https"

    def call(self, method, path, data=None):
        u = urlsplit(self.url)
        if self.tls:
            client = http.client.HTTPSConnection(
                u.hostname, u.port, context=context, timeout=30
            )
        else:
            client = http.client.HTTPConnection(u.hostname, u.port, timeout=30)
        headers = {"Origin": self.url, "X-AirBridge": "1"}
        if self.cookie:
            headers["Cookie"] = self.cookie
        if isinstance(data, bytes):
            headers["X-Chunk-SHA256"] = hashlib.sha256(data).hexdigest()
        elif data is not None:
            data = json.dumps(data)
        client.request(method, "/api/" + path, body=data, headers=headers)
        res = client.getresponse()
        assert res.status == 200, (res.status, res.read(200))
        if res.getheader("Set-Cookie"):
            raw = res.getheader("Set-Cookie")
            if self.tls:
                assert (
                    "Secure" in raw and "HttpOnly" in raw and "SameSite=Strict" in raw
                )
            self.cookie = raw.split(";")[0]
        if path.endswith("/file"):
            h = hashlib.sha256()
            while block := res.read(131072):
                h.update(block)
            result = h.hexdigest()
        else:
            result = json.load(res)
        client.close()
        return result


with tempfile.TemporaryDirectory() as folder:
    cert = Path(folder) / "cert.pem"
    key = Path(folder) / "key.pem"
    subprocess.run(
        [
            "openssl",
            "req",
            "-x509",
            "-newkey",
            "rsa:2048",
            "-nodes",
            "-days",
            "1",
            "-keyout",
            str(key),
            "-out",
            str(cert),
            "-subj",
            "/CN=AirBridge test",
            "-addext",
            "subjectAltName=IP:" + args.ip,
        ],
        check=True,
        stderr=subprocess.PIPE,
    )
    context = ssl.create_default_context(cafile=str(cert))
    try:
        host, addr = launch()
        peer = Client(addr)
        code = host.call("POST", "code")["code"]
        peer.call("POST", "login", {"code": code, "name": "TLS test", "kind": "tablet"})
        row = peer.call(
            "POST",
            "items",
            {"name": "large.bin", "size": size, "kind": "file", "to": "host"},
        )
        path = "items/" + row["id"]
        source = hashlib.sha256()
        for off in range(0, size, 4 << 20):
            block = os.urandom(min(4 << 20, size - off))
            source.update(block)
            row = peer.call("PUT", path + "/chunk?offset=" + str(off), block)
            if off == 4 << 20:
                stop()
                host, _ = launch()
                resumed = peer.call("GET", path)
                assert (
                    resumed["offset"] == 8 << 20
                    and resumed["sha256"] == source.hexdigest()
                )
        assert row["status"] == "complete" and row["sha256"] == source.hexdigest()
        assert peer.call("GET", path + "/file") == source.hexdigest()
        host.call("DELETE", path)
    finally:
        if proc.poll() is None:
            stop()
    print(
        f"PASS TLS, kill at 8 MiB, resumed, {size} bytes verified. Server peaks (KiB): {peaks}"
    )
