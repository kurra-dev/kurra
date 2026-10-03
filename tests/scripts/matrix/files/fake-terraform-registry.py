#!/usr/bin/env python3
"""Throwaway upstream Terraform registry for the matrix: the registry protocols
on one port and the module archives, provider zips, SHA256SUMS files and
signatures on a SECOND port, so a mirror's credential handling across hosts is
exercised. Records every request (port, method, path, whether it carried an
Authorization header) and answers 404 for anything else. Standard library only.

  fake-terraform-registry.py INDEX_PORT FILES_PORT DIR MODULE|PROVIDER...

  MODULE   namespace/name/system   (version 1.0.0, archive DIR/module.tgz)
  PROVIDER namespace/type          (version 1.0.0, files under DIR/prov/<type>/:
                                    SHA256SUMS, SHA256SUMS.sig, key.asc, key_id
                                    and terraform-provider-<type>_1.0.0_<os>_<arch>.zip)

index port:
GET /.well-known/terraform.json
GET /v1/modules/<ns>/<name>/<system>/versions
GET /v1/modules/<ns>/<name>/<system>/1.0.0/download   204 + X-Terraform-Get on the files port
GET /v1/providers/<ns>/<type>/versions
GET /v1/providers/<ns>/<type>/1.0.0/download/<os>/<arch>
GET /__requests             JSON list of "port METHOD path auth=yes|no" strings
PUT /__files_base           body: the files host's base URL as the mirror reaches it
files port:
GET /mod/<ns>/<name>/<system>.tgz
GET /prov/<type>/<file>
"""
import hashlib
import json
import os
import sys
import threading
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

INDEX_PORT = int(sys.argv[1])
FILES_PORT = int(sys.argv[2])
DIR = sys.argv[3]
MODULES = set()
PROVIDERS = set()
for spec in sys.argv[4:]:
    (MODULES if spec.count("/") == 2 else PROVIDERS).add(spec)
VERSION = "1.0.0"
SEEN = []
CONFIG = {"files_base": ""}


def read(path):
    with open(os.path.join(DIR, path), "rb") as f:
        return f.read()


def provider_files(ptype):
    d = os.path.join(DIR, "prov", ptype)
    return sorted(os.listdir(d))


def platforms(ptype):
    out = []
    for name in provider_files(ptype):
        if name.endswith(".zip"):
            parts = name[: -len(".zip")].split("_")
            out.append({"os": parts[-2], "arch": parts[-1], "file": name})
    return out


class Handler(BaseHTTPRequestHandler):
    port = ""

    def log_message(self, *args):
        pass

    def send(self, status, body, ctype="application/json", head=False, extra=None):
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if not head:
            self.wfile.write(body)

    def js(self, status, obj, head=False):
        self.send(status, json.dumps(obj).encode(), head=head)

    def serve(self, head=False):
        path = self.path.split("?")[0]
        auth = "yes" if self.headers.get("Authorization") else "no"
        if path != "/__requests":
            SEEN.append("%s %s %s auth=%s" % (self.port, self.command, path, auth))
        if path == "/__requests":
            return self.js(200, SEEN, head)
        if self.port == "files":
            return self.serve_files(path, head)
        if path == "/.well-known/terraform.json":
            return self.js(200, {"modules.v1": "/v1/modules/", "providers.v1": "/v1/providers/"}, head)
        parts = path.strip("/").split("/")
        if parts[:2] == ["v1", "modules"]:
            return self.serve_module(parts[2:], head)
        if parts[:2] == ["v1", "providers"]:
            return self.serve_provider(parts[2:], head)
        self.js(404, {"errors": ["not found"]}, head)

    def serve_module(self, parts, head):
        if len(parts) >= 4 and "/".join(parts[:3]) in MODULES:
            ns, name, system = parts[:3]
            if parts[3:] == ["versions"]:
                return self.js(200, {"modules": [{"source": "/".join(parts[:3]), "versions": [{"version": VERSION}]}]}, head)
            if parts[3:] == [VERSION, "download"]:
                loc = "%s/mod/%s/%s/%s.tgz?archive=tar.gz" % (CONFIG["files_base"], ns, name, system)
                return self.send(204, b"", head=True, extra={"X-Terraform-Get": loc})
        self.js(404, {"errors": ["not found"]}, head)

    def serve_provider(self, parts, head):
        if len(parts) >= 3 and "/".join(parts[:2]) in PROVIDERS:
            ns, ptype = parts[:2]
            plats = platforms(ptype)
            if parts[2:] == ["versions"]:
                doc = {"versions": [{
                    "version": VERSION, "protocols": ["5.0"],
                    "platforms": [{"os": p["os"], "arch": p["arch"]} for p in plats]}]}
                return self.js(200, doc, head)
            if len(parts) == 6 and parts[2] == VERSION and parts[3] == "download":
                for p in plats:
                    if p["os"] == parts[4] and p["arch"] == parts[5]:
                        base = "%s/prov/%s/" % (CONFIG["files_base"], ptype)
                        zipbytes = read("prov/%s/%s" % (ptype, p["file"]))
                        doc = {
                            "protocols": ["5.0"], "os": p["os"], "arch": p["arch"], "filename": p["file"],
                            "download_url": base + p["file"],
                            "shasums_url": base + "SHA256SUMS",
                            "shasums_signature_url": base + "SHA256SUMS.sig",
                            "shasum": hashlib.sha256(zipbytes).hexdigest(),
                            "signing_keys": {"gpg_public_keys": [{
                                "key_id": read("prov/%s/key_id" % ptype).decode().strip(),
                                "ascii_armor": read("prov/%s/key.asc" % ptype).decode(),
                            }]},
                        }
                        return self.js(200, doc, head)
        self.js(404, {"errors": ["not found"]}, head)

    def serve_files(self, path, head):
        parts = path.strip("/").split("/")
        if parts[0] == "mod" and len(parts) == 4 and parts[3].endswith(".tgz"):
            if "/".join([parts[1], parts[2], parts[3][:-4]]) in MODULES:
                return self.send(200, read("module.tgz"), "application/gzip", head)
        if parts[0] == "prov" and len(parts) == 3 and parts[2] in provider_files(parts[1]):
            return self.send(200, read("prov/%s/%s" % (parts[1], parts[2])), "application/octet-stream", head)
        self.send(404, b"not found", "text/plain", head)

    def do_GET(self):
        self.serve()

    def do_HEAD(self):
        self.serve(head=True)

    def do_PUT(self):
        length = int(self.headers.get("Content-Length") or 0)
        CONFIG["files_base"] = self.rfile.read(length).decode().strip()
        self.send(200, b"ok", "text/plain")


class Index(Handler):
    port = "index"


class Files(Handler):
    port = "files"


files_server = ThreadingHTTPServer(("0.0.0.0", FILES_PORT), Files)
threading.Thread(target=files_server.serve_forever, daemon=True).start()
ThreadingHTTPServer(("0.0.0.0", INDEX_PORT), Index).serve_forever()
