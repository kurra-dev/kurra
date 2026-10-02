#!/usr/bin/env python3
"""Throwaway npm registry for the matrix: serves one version (1.0.0) of each
package named on the command line, records every request it receives, and
answers 404 for anything else. Standard library only.

  fake-npm-registry.py PORT NAME [NAME...]

GET /<name>               packument (name may be scoped, slash or %2f)
GET /<name>/-/<file>.tgz  tarball
GET /-/ping               {}
POST /-/npm/v1/security/* {}
GET /__requests           JSON list of "METHOD path" strings seen so far
"""
import gzip
import hashlib
import base64
import io
import json
import sys
import tarfile
import urllib.parse
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
NAMES = set(sys.argv[2:])
SEEN = []


def tarball(name):
    pkg = json.dumps({"name": name, "version": "1.0.0", "main": "index.js"}).encode()
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w") as tar:
        for path, data in (("package/package.json", pkg), ("package/index.js", b"module.exports = 'upstream'\n")):
            info = tarfile.TarInfo(path)
            info.size = len(data)
            info.mtime = 0
            tar.addfile(info, io.BytesIO(data))
    out = io.BytesIO()
    with gzip.GzipFile(fileobj=out, mode="wb", mtime=0) as gz:
        gz.write(raw.getvalue())
    return out.getvalue()


def packument(name, host):
    data = tarball(name)
    base = name.split("/")[-1]
    return {
        "name": name,
        "dist-tags": {"latest": "1.0.0"},
        "time": {"created": "2020-01-01T00:00:00.000Z", "1.0.0": "2020-01-01T00:00:00.000Z"},
        "versions": {
            "1.0.0": {
                "name": name,
                "version": "1.0.0",
                "dist": {
                    "tarball": "http://%s/%s/-/%s-1.0.0.tgz" % (host, name, base),
                    "shasum": hashlib.sha1(data).hexdigest(),
                    "integrity": "sha512-" + base64.b64encode(hashlib.sha512(data).digest()).decode(),
                },
            }
        },
    }


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, status, body, ctype="application/json", head=False):
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if not head:
            self.wfile.write(body)

    def serve(self, head=False):
        path = urllib.parse.unquote(self.path.split("?")[0])
        SEEN.append("%s %s" % (self.command, path))
        if path == "/__requests":
            return self.send(200, json.dumps(SEEN).encode(), head=head)
        if path == "/-/ping":
            return self.send(200, b"{}", head=head)
        if "/-/" in path.lstrip("/"):
            name = path.lstrip("/").split("/-/")[0]
            if name in NAMES and path.endswith(".tgz"):
                return self.send(200, tarball(name), "application/octet-stream", head)
        else:
            name = path.lstrip("/")
            if name in NAMES:
                return self.send(200, json.dumps(packument(name, self.headers.get("Host"))).encode(), head=head)
        self.send(404, b'{"error":"not found"}', head=head)

    def do_GET(self):
        self.serve()

    def do_HEAD(self):
        self.serve(head=True)

    def do_POST(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length).decode("utf-8", "replace")
        SEEN.append("POST %s %s" % (urllib.parse.unquote(self.path), body))
        self.send(200, b"{}")


ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
