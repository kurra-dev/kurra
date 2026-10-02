#!/usr/bin/env python3
"""Throwaway PyPI upstream for the matrix: an index on one port and the files
on a SECOND port, so a mirror's file-host rewrite is exercised. Records every
request (with whether it carried an Authorization header) and answers 404 for
anything else. Standard library only.

  fake-pypi-index.py INDEX_PORT FILES_PORT NAME:json|html [NAME:json|html...]

GET /simple/<name>/       PEP 691 JSON for a "json" project when the client
                          accepts it, else PEP 503 HTML; an "html" project
                          answers 406 to a JSON-only Accept and serves HTML
GET /__requests           JSON list of "METHOD path auth=yes|no" strings
PUT /__files_base         body: the files host's base URL as the mirror reaches it
files port:
GET /packages/<file>.whl[.metadata]   a one-file wheel (1.0) and its metadata
"""
import hashlib
import io
import json
import sys
import threading
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

INDEX_PORT = int(sys.argv[1])
FILES_PORT = int(sys.argv[2])
PROJECTS = dict(a.split(":", 1) for a in sys.argv[3:])
SEEN = []
CONFIG = {"files_base": ""}


def norm(name):
    return name.replace("-", "_").replace(".", "_").lower()


def wheel(name):
    mod = norm(name)
    dist = "%s-1.0.dist-info" % mod
    meta = "Metadata-Version: 2.1\nName: %s\nVersion: 1.0\nRequires-Python: >=3.8\n" % name
    files = [
        ("%s/__init__.py" % mod, "VALUE = 'upstream'\n"),
        ("%s/METADATA" % dist, meta),
        ("%s/WHEEL" % dist, "Wheel-Version: 1.0\nGenerator: matrix\nRoot-Is-Purelib: true\nTag: py3-none-any\n"),
        ("%s/RECORD" % dist, "%s/__init__.py,,\n%s/METADATA,,\n%s/WHEEL,,\n%s/RECORD,,\n" % (mod, dist, dist, dist)),
    ]
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as z:
        for path, data in files:
            info = zipfile.ZipInfo(path, (2020, 1, 1, 0, 0, 0))
            z.writestr(info, data)
    return "%s-1.0-py3-none-any.whl" % mod, out.getvalue(), meta.encode()


def index_json(name):
    fname, data, meta = wheel(name)
    return {
        "meta": {"api-version": "1.1"},
        "name": name,
        "files": [{
            "filename": fname,
            "url": "%s/packages/%s" % (CONFIG["files_base"], fname),
            "hashes": {"sha256": hashlib.sha256(data).hexdigest()},
            "requires-python": ">=3.8",
            "core-metadata": {"sha256": hashlib.sha256(meta).hexdigest()},
        }],
    }


def index_html(name):
    j = index_json(name)["files"][0]
    return (
        '<!DOCTYPE html><html><body><a href="%s#sha256=%s" data-requires-python="&gt;=3.8" '
        'data-core-metadata="sha256=%s">%s</a></body></html>'
        % (j["url"], j["hashes"]["sha256"], j["core-metadata"]["sha256"], j["filename"])
    ).encode()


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
        if path.startswith("/simple/"):
            name = path[len("/simple/"):].strip("/")
            kind = PROJECTS.get(name)
            if kind:
                accept = self.headers.get("Accept", "")
                if "vnd.pypi.simple.v1+json" in accept and kind == "json":
                    return self.send(200, json.dumps(index_json(name)).encode(), "application/vnd.pypi.simple.v1+json", head)
                if kind == "html" and "vnd.pypi.simple.v1+json" in accept and "text/html" not in accept:
                    return self.send(406, b"not acceptable", "text/plain", head)
                return self.send(200, index_html(name), "text/html", head)
        elif path.startswith("/packages/"):
            fname = path[len("/packages/"):]
            for name in PROJECTS:
                wname, data, meta = wheel(name)
                if fname == wname:
                    return self.send(200, data, "application/octet-stream", head)
                if fname == wname + ".metadata":
                    return self.send(200, meta, "text/plain", head)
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
