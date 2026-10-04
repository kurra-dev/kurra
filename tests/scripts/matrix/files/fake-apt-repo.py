#!/usr/bin/env python3
"""Throwaway apt repository for the matrix: serves a directory (dists/, pool/,
and a flat repository under flat/) over HTTP, records every request (with
whether it carried an Authorization header) and answers 404 for anything else.
Standard library only.

  fake-apt-repo.py PORT ROOT [REDIRECT_BASE]

With REDIRECT_BASE, a request for pool/main/*/far-*/<file> is answered with a
302 to REDIRECT_BASE/<same path>, the way a redirector sends a client to
another host; the instance on that host serves the same ROOT without a
redirect.

GET /<path>                  a file under ROOT
GET /__requests              JSON list of "METHOD path auth=yes|no"
GET /__auths                 JSON list of the distinct Authorization values seen
"""
import json
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
ROOT = os.path.realpath(sys.argv[2])
REDIRECT_BASE = sys.argv[3] if len(sys.argv) > 3 else ""
SEEN = []
AUTHS = set()


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, body=b"", ctype="application/octet-stream", headers=None):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def do_GET(self):
        path = self.path.split("?", 1)[0]
        if path == "/__requests":
            return self.reply(200, json.dumps(SEEN).encode(), "application/json")
        if path == "/__auths":
            return self.reply(200, json.dumps(sorted(AUTHS)).encode(), "application/json")
        auth = self.headers.get("Authorization")
        SEEN.append("%s %s auth=%s" % (self.command, path, "yes" if auth else "no"))
        if auth:
            AUTHS.add(auth)
        rel = path.lstrip("/")
        if REDIRECT_BASE and rel.startswith("pool/") and "/far-" in rel:
            return self.reply(302, b"", headers={"Location": REDIRECT_BASE + "/" + rel})
        full = os.path.realpath(os.path.join(ROOT, rel))
        if not full.startswith(ROOT + os.sep) or not os.path.isfile(full):
            return self.reply(404, b"not found\n", "text/plain")
        with open(full, "rb") as f:
            self.reply(200, f.read())

    do_HEAD = do_GET


ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
