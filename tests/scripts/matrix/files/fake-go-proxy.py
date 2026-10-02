#!/usr/bin/env python3
"""Throwaway Go module proxy for the matrix. The proxy answers on one port and
sends every module zip to a SECOND port by redirect, so a mirror's credential
handling across hosts is exercised. Serves version v1.0.0 of each module path
named on the command line, records every request (with whether it carried an
Authorization header) and answers 404 for anything else. Standard library only.

  fake-go-proxy.py PROXY_PORT FILES_PORT MODULE [MODULE...]

proxy port:
GET /<module>/@v/list            v1.0.0
GET /<module>/@latest            the .info of v1.0.0
GET /<module>/@v/v1.0.0.info     {"Version", "Time"}
GET /<module>/@v/v1.0.0.mod      the go.mod
GET /<module>/@v/v1.0.0.zip      302 to the files port (set with PUT /__files_base)
GET /__requests                  JSON list of "METHOD path auth=yes|no" strings
PUT /__files_base                body: the files host's base URL as the mirror reaches it
files port:
GET /<module>/@v/v1.0.0.zip      the module zip
Requests on the files port are recorded with a "files " prefix.
"""
import io
import json
import sys
import threading
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PROXY_PORT = int(sys.argv[1])
FILES_PORT = int(sys.argv[2])
MODULES = set(sys.argv[3:])
SEEN = []
CONFIG = {"files_base": ""}
VERSION = "v1.0.0"
INFO = json.dumps({"Version": VERSION, "Time": "2024-01-01T00:00:00Z"}).encode()


def gomod(module):
    return ("module %s\n\ngo 1.21\n" % module).encode()


def module_zip(module):
    root = "%s@%s" % (module, VERSION)
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w", zipfile.ZIP_DEFLATED) as z:
        for name, text in (
            ("go.mod", gomod(module).decode()),
            ("lib.go", 'package lib\n\nconst Value = "upstream"\n'),
        ):
            info = zipfile.ZipInfo("%s/%s" % (root, name), date_time=(2024, 1, 1, 0, 0, 0))
            info.compress_type = zipfile.ZIP_DEFLATED
            info.external_attr = 0o644 << 16
            z.writestr(info, text)
    return out.getvalue()


def split(path):
    """Returns (module, rest) for /<module>/@v/<rest> or /<module>/@latest."""
    path = path.lstrip("/")
    if path.endswith("/@latest"):
        return path[: -len("/@latest")], "@latest"
    module, sep, rest = path.partition("/@v/")
    return (module, rest) if sep else (None, None)


class Handler(BaseHTTPRequestHandler):
    prefix = ""

    def log_message(self, *args):
        pass

    def send(self, status, body, ctype, head=False, headers=None):
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if not head:
            self.wfile.write(body)

    def serve(self, head=False):
        path = self.path.split("?")[0]
        auth = "yes" if self.headers.get("Authorization") else "no"
        if path != "/__requests":
            SEEN.append("%s%s %s auth=%s" % (self.prefix, self.command, path, auth))
        if path == "/__requests":
            return self.send(200, json.dumps(SEEN).encode(), "application/json", head)
        module, rest = split(path)
        if module in MODULES:
            if rest == "list":
                return self.send(200, (VERSION + "\n").encode(), "text/plain", head)
            if rest in ("@latest", VERSION + ".info"):
                return self.send(200, INFO, "application/json", head)
            if rest == VERSION + ".mod":
                return self.send(200, gomod(module), "text/plain", head)
            if rest == VERSION + ".zip":
                if self.prefix:
                    return self.send(200, module_zip(module), "application/zip", head)
                if CONFIG["files_base"]:
                    return self.send(302, b"", "text/plain", head, {"Location": CONFIG["files_base"] + path})
        self.send(404, b"not found", "text/plain", head)

    def do_GET(self):
        self.serve()

    def do_HEAD(self):
        self.serve(head=True)

    def do_PUT(self):
        length = int(self.headers.get("Content-Length") or 0)
        CONFIG["files_base"] = self.rfile.read(length).decode().strip()
        self.send(200, b"ok", "text/plain")


class FilesHandler(Handler):
    prefix = "files "


files_server = ThreadingHTTPServer(("0.0.0.0", FILES_PORT), FilesHandler)
threading.Thread(target=files_server.serve_forever, daemon=True).start()
ThreadingHTTPServer(("0.0.0.0", PROXY_PORT), Handler).serve_forever()
