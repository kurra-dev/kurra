#!/usr/bin/env python3
"""Throwaway classic Helm chart repository for the matrix: serves the files of
a directory (index.yaml, chart archives, provenance files), records every
request with whether it carried an Authorization header, can require HTTP Basic
credentials and can be switched off. Standard library only.

  fake-helm-repo.py PORT DIR [USER:PASSWORD]

GET /<file>        a file of DIR, 404 if there is none; 401 without the
                   credentials when they are required; 503 while switched off
POST /__down       answer 503 to every file request from now on
POST /__up         answer normally again
GET /__requests    JSON list of "GET /path auth=yes|no"
GET /__auths       JSON list of the distinct Authorization values seen
"""
import base64
import json
import os
import sys
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
ROOT = os.path.abspath(sys.argv[2])
WANT = None
if len(sys.argv) > 3:
    WANT = "Basic " + base64.b64encode(sys.argv[3].encode()).decode()
SEEN = []
AUTHS = set()
STATE = {"down": False}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, status, body=b"", ctype="text/plain"):
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def do_POST(self):
        if self.path == "/__down":
            STATE["down"] = True
        elif self.path == "/__up":
            STATE["down"] = False
        else:
            return self.reply(404)
        self.reply(200, b"ok")

    def do_GET(self):
        if self.path == "/__requests":
            return self.reply(200, json.dumps(SEEN).encode(), "application/json")
        if self.path == "/__auths":
            return self.reply(200, json.dumps(sorted(AUTHS)).encode(), "application/json")
        auth = self.headers.get("Authorization", "")
        SEEN.append("GET %s auth=%s" % (self.path, "yes" if auth else "no"))
        if auth:
            AUTHS.add(auth)
        if STATE["down"]:
            return self.reply(503, b"switched off")
        if WANT is not None and auth != WANT:
            return self.reply(401, b"credentials required")
        path = os.path.abspath(os.path.join(ROOT, self.path.lstrip("/").split("?")[0]))
        if not path.startswith(ROOT + os.sep) or not os.path.isfile(path):
            return self.reply(404, b"not found")
        with open(path, "rb") as f:
            self.reply(200, f.read(), "application/octet-stream")

    do_HEAD = do_GET


ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
