#!/usr/bin/env python3
"""Throwaway Cargo upstream for the matrix: a sparse index on one port and the
crate downloads on a SECOND port, so a mirror's credential handling across
hosts is exercised. Serves version 1.0.0 of each crate named on the command
line, records every request (with whether it carried an Authorization header)
and answers 404 for anything else. Standard library only.

  fake-cargo-index.py INDEX_PORT FILES_PORT NAME [NAME...]

index port:
GET /config.json            dl points at the files port (set with PUT /__files_base)
GET /<index path>           NDJSON index file of a crate
GET /__requests             JSON list of "METHOD path auth=yes|no" strings
PUT /__files_base           body: the files host's base URL as the mirror reaches it
files port:
GET /dl/<name>/<version>    the .crate
"""
import gzip
import hashlib
import io
import json
import sys
import tarfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

INDEX_PORT = int(sys.argv[1])
FILES_PORT = int(sys.argv[2])
NAMES = set(sys.argv[3:])
SEEN = []
CONFIG = {"files_base": ""}


def index_path(name):
    n = name.lower()
    if len(n) <= 2:
        return "%d/%s" % (len(n), n)
    if len(n) == 3:
        return "3/%s/%s" % (n[0], n)
    return "%s/%s/%s" % (n[:2], n[2:4], n)


PATHS = {index_path(n): n for n in NAMES}


def crate(name):
    root = "%s-1.0.0" % name
    files = [
        ("%s/Cargo.toml" % root, '[package]\nname = "%s"\nversion = "1.0.0"\nedition = "2021"\n' % name),
        ("%s/src/lib.rs" % root, 'pub fn value() -> &\'static str { "upstream" }\n'),
    ]
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w") as tar:
        for path, text in files:
            data = text.encode()
            info = tarfile.TarInfo(path)
            info.size = len(data)
            info.mtime = 0
            tar.addfile(info, io.BytesIO(data))
    out = io.BytesIO()
    with gzip.GzipFile(fileobj=out, mode="wb", mtime=0) as gz:
        gz.write(raw.getvalue())
    return out.getvalue()


def index_line(name):
    return json.dumps({
        "name": name,
        "vers": "1.0.0",
        "deps": [],
        "cksum": hashlib.sha256(crate(name)).hexdigest(),
        "features": {},
        "yanked": False,
        "links": None,
        "v": 2,
    }).encode() + b"\n"


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, status, body, ctype, head=False):
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if not head:
            self.wfile.write(body)

    def serve(self, head=False):
        path = self.path.split("?")[0]
        auth = "yes" if self.headers.get("Authorization") else "no"
        if path != "/__requests":
            SEEN.append("%s %s auth=%s" % (self.command, path, auth))
        if path == "/__requests":
            return self.send(200, json.dumps(SEEN).encode(), "application/json", head)
        if path == "/config.json":
            cfg = {"dl": "%s/dl/{crate}/{version}" % CONFIG["files_base"], "api": "http://unused.invalid"}
            return self.send(200, json.dumps(cfg).encode(), "application/json", head)
        if path.startswith("/dl/"):
            parts = path[len("/dl/"):].split("/")
            if len(parts) == 2 and parts[0] in NAMES and parts[1] == "1.0.0":
                return self.send(200, crate(parts[0]), "application/octet-stream", head)
        elif path.lstrip("/") in PATHS:
            return self.send(200, index_line(PATHS[path.lstrip("/")]), "text/plain", head)
        self.send(404, b"not found", "text/plain", head)

    def do_GET(self):
        self.serve()

    def do_HEAD(self):
        self.serve(head=True)

    def do_PUT(self):
        length = int(self.headers.get("Content-Length") or 0)
        CONFIG["files_base"] = self.rfile.read(length).decode().strip()
        self.send(200, b"ok", "text/plain")


files_server = ThreadingHTTPServer(("0.0.0.0", FILES_PORT), Handler)
threading.Thread(target=files_server.serve_forever, daemon=True).start()
ThreadingHTTPServer(("0.0.0.0", INDEX_PORT), Handler).serve_forever()
