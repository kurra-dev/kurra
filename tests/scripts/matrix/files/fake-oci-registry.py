#!/usr/bin/env python3
"""Throwaway upstream Docker registry for the matrix: the distribution API on
one port and the blob bytes on a SECOND port (reached through a redirect to a
different host name, as a CDN-backed registry does), so a mirror's credential
handling across hosts is exercised. It runs the token flow of a public
registry: every manifest and blob request needs a bearer token, a token request
without credentials earns an anonymous token and one with the right Basic
credentials earns a credentialed token. Records every request (port, method,
path with query, how it authenticated) and answers 404 for anything else.
Standard library only.

  fake-oci-registry.py INDEX_PORT FILES_PORT USER SECRET REPO...

Each REPO holds one single-layer image tagged v1.

index port:
GET  /v2/<repo>/manifests/<tag|digest>   401 + Bearer challenge without a token
GET  /v2/<repo>/blobs/<digest>           307 to the files host
GET  /token                             anonymous or credentialed token
GET  /__requests                         JSON list of "port METHOD path auth=none|basic|bearer-anon|bearer-cred"
PUT  /__files_base                       body: the files host's base URL as the mirror reaches it
files port:
GET  /blob/<digest>
"""
import base64
import hashlib
import io
import json
import sys
import tarfile
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

INDEX_PORT = int(sys.argv[1])
FILES_PORT = int(sys.argv[2])
USER = sys.argv[3]
SECRET = sys.argv[4]
REPOS = sys.argv[5:]
TOKENS = {"anon-token": "bearer-anon", "cred-token": "bearer-cred"}
MANIFEST_TYPE = "application/vnd.oci.image.manifest.v1+json"
SEEN = []
CONFIG = {"files_base": ""}
LOCK = threading.Lock()


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def build_image(repo):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w") as tar:
        payload = ("hello from " + repo + "\n").encode()
        info = tarfile.TarInfo("hello.txt")
        info.size = len(payload)
        info.mtime = 0
        tar.addfile(info, io.BytesIO(payload))
    layer = buf.getvalue()
    config = json.dumps(
        {"architecture": "amd64", "os": "linux", "rootfs": {"type": "layers", "diff_ids": [digest(layer)]}}
    ).encode()
    manifest = json.dumps(
        {
            "schemaVersion": 2,
            "mediaType": MANIFEST_TYPE,
            "config": {"mediaType": "application/vnd.oci.image.config.v1+json", "digest": digest(config), "size": len(config)},
            "layers": [{"mediaType": "application/vnd.oci.image.layer.v1.tar", "digest": digest(layer), "size": len(layer)}],
        },
        sort_keys=True,
    ).encode()
    return {"layer": layer, "config": config, "manifest": manifest}


IMAGES = {repo: build_image(repo) for repo in REPOS}
BLOBS = {}
for _img in IMAGES.values():
    BLOBS[digest(_img["layer"])] = _img["layer"]
    BLOBS[digest(_img["config"])] = _img["config"]


class Handler(BaseHTTPRequestHandler):
    port = ""

    def log_message(self, *args):
        pass

    def auth_kind(self):
        header = self.headers.get("Authorization", "")
        if header.startswith("Basic "):
            return "basic"
        if header.startswith("Bearer "):
            return TOKENS.get(header[7:], "bearer-unknown")
        return "none"

    def record(self):
        with LOCK:
            SEEN.append("%s %s %s auth=%s" % (self.port, self.command, self.path, self.auth_kind()))

    def send(self, status, body=b"", ctype="application/json", head=False, extra=None):
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if not head:
            self.wfile.write(body)

    def challenge(self):
        realm = "http://%s/token" % self.headers.get("Host")
        self.send(401, b'{"errors":[{"code":"UNAUTHORIZED","message":"authentication required"}]}',
                  extra={"Www-Authenticate": 'Bearer realm="%s",service="fake"' % realm})

    def do_HEAD(self):
        self.route(True)

    def do_GET(self):
        self.route(False)

    def do_PUT(self):
        self.record()
        if self.path == "/__files_base":
            n = int(self.headers.get("Content-Length", "0"))
            CONFIG["files_base"] = self.rfile.read(n).decode().strip()
            return self.send(204)
        self.send(404)

    def route(self, head):
        path = self.path.split("?", 1)[0]
        if self.port == "index" and path == "/__requests":
            with LOCK:
                return self.send(200, json.dumps(SEEN).encode(), head=head)
        self.record()
        if self.port == "files":
            if path.startswith("/blob/") and path[6:] in BLOBS:
                return self.send(200, BLOBS[path[6:]], "application/octet-stream", head)
            return self.send(404)
        if path == "/token":
            kind = self.auth_kind()
            if kind == "none":
                return self.send(200, json.dumps({"token": "anon-token"}).encode())
            if self.headers.get("Authorization") == "Basic " + base64.b64encode((USER + ":" + SECRET).encode()).decode():
                return self.send(200, json.dumps({"token": "cred-token"}).encode())
            return self.send(401, b'{"errors":[{"code":"UNAUTHORIZED"}]}')
        if path == "/v2/":
            return self.send(200, b"{}")
        parts = path.split("/")
        # /v2/<repo...>/<kind>/<ref>
        if len(parts) < 5 or parts[1] != "v2":
            return self.send(404)
        kind, ref = parts[-2], parts[-1]
        repo = "/".join(parts[2:-2])
        if self.auth_kind() not in ("bearer-anon", "bearer-cred"):
            return self.challenge()
        img = IMAGES.get(repo)
        if img is None:
            return self.send(404, b'{"errors":[{"code":"NAME_UNKNOWN"}]}')
        if kind == "manifests" and ref in ("v1", digest(img["manifest"])):
            return self.send(200, img["manifest"], MANIFEST_TYPE, head, {"Docker-Content-Digest": digest(img["manifest"])})
        if kind == "blobs" and ref in BLOBS:
            return self.send(307, b"", "text/plain", head, {"Location": "%s/blob/%s" % (CONFIG["files_base"], ref)})
        return self.send(404, b'{"errors":[{"code":"MANIFEST_UNKNOWN"}]}')


def serve(port, label):
    cls = type("H" + label, (Handler,), {"port": label})
    ThreadingHTTPServer(("0.0.0.0", port), cls).serve_forever()


threading.Thread(target=serve, args=(FILES_PORT, "files"), daemon=True).start()
serve(INDEX_PORT, "index")
