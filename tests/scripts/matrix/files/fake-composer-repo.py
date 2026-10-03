#!/usr/bin/env python3
"""Throwaway Composer repository for the matrix: a "provider v2" server that
serves version 1.0.0 of each package named on the command line, records every
request (with whether it carried an Authorization header) and answers 404 for
anything else. The package zips are built here, so no registry is contacted.
Standard library only.

  fake-composer-repo.py PORT DISTBASE NAME=own|far [NAME=own|far...]

A "far" package's dist URL is on DISTBASE (a second host), an "own" package's
on the host the request came to. Every instance serves the zips of all its
names at /zip/<vendor>/<name>.zip, so a second instance can be the far host.

GET /packages.json                  repository root with metadata-url
GET /p2/<vendor>/<name>.json        the package's versions (~dev is a 404)
GET /zip/<vendor>/<name>.zip        the package archive
GET /__requests                     JSON list of "METHOD path auth=yes|no"
GET /__auths                        JSON list of the distinct Authorization values seen
"""
import hashlib
import io
import json
import sys
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
DISTBASE = sys.argv[2]
PACKAGES = {}
for arg in sys.argv[3:]:
    name, _, where = arg.partition("=")
    PACKAGES[name] = where or "own"
SEEN = []
AUTHS = set()


def archive(name):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        for path, data in (
            ("composer.json", json.dumps({"name": name, "description": "matrix upstream package"})),
            ("src/val.txt", "upstream %s\n" % name),
        ):
            info = zipfile.ZipInfo(path, (2024, 1, 1, 0, 0, 0))
            z.writestr(info, data)
    return out.getvalue()


def reference(name):
    return hashlib.sha1(("ref:" + name).encode()).hexdigest()


def provider(name, host):
    base = ("http://" + host) if PACKAGES[name] == "own" else DISTBASE
    zipped = archive(name)
    return {
        "minified": "composer/2.0",
        "packages": {
            name: [
                {
                    "name": name,
                    "description": "matrix upstream package",
                    "version": "1.0.0",
                    "version_normalized": "1.0.0.0",
                    "time": "2024-01-01T00:00:00+00:00",
                    "dist": {
                        "type": "zip",
                        "url": "%s/zip/%s.zip" % (base, name),
                        "reference": reference(name),
                        "shasum": hashlib.sha1(zipped).hexdigest(),
                    },
                }
            ]
        },
    }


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
        authz = self.headers.get("Authorization")
        auth = "yes" if authz else "no"
        if authz:
            AUTHS.add(authz)
        if not path.startswith("/__"):
            SEEN.append("%s %s auth=%s" % (self.command, path, auth))
        if path == "/__requests":
            return self.send(200, json.dumps(SEEN).encode(), "application/json", head)
        if path == "/__auths":
            return self.send(200, json.dumps(sorted(AUTHS)).encode(), "application/json", head)
        if path == "/packages.json":
            return self.send(200, json.dumps({"metadata-url": "/p2/%package%.json"}).encode(), "application/json", head)
        if path.startswith("/p2/") and path.endswith(".json"):
            name = path[len("/p2/"):-len(".json")]
            if name in PACKAGES:
                host = self.headers.get("Host", "localhost:%d" % PORT)
                return self.send(200, json.dumps(provider(name, host)).encode(), "application/json", head)
        if path.startswith("/zip/") and path.endswith(".zip"):
            name = path[len("/zip/"):-len(".zip")]
            if name in PACKAGES:
                return self.send(200, archive(name), "application/zip", head)
        self.send(404, b"not found", "text/plain", head)

    def do_GET(self):
        self.serve()

    def do_HEAD(self):
        self.serve(head=True)


ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
