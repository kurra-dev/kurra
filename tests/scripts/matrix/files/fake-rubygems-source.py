#!/usr/bin/env python3
"""Throwaway RubyGems upstream for the matrix: a compact-index server that
serves version 1.0.0 of each gem named on the command line, records every
request (with whether it carried an Authorization header) and answers 404 for
anything else. The .gem files are built here (metadata.gz plus data.tar.gz),
so no registry is contacted. Standard library only.

  fake-rubygems-source.py PORT NAME [NAME...]

GET /versions             compact index: every gem and the md5 of its info
GET /names                compact index: the gem names
GET /info/<name>          one gem's versions with checksum
GET /gems/<name>-1.0.0.gem
GET /__requests           JSON list of "METHOD path auth=yes|no" strings
"""
import gzip
import hashlib
import io
import json
import sys
import tarfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

PORT = int(sys.argv[1])
NAMES = sorted(set(sys.argv[2:]))
SEEN = []


def metadata(name):
    return (
        "--- !ruby/object:Gem::Specification\n"
        "name: %s\n"
        "version: !ruby/object:Gem::Version\n"
        "  version: 1.0.0\n"
        "platform: ruby\n"
        "authors:\n- matrix\n"
        "autorequire:\n"
        "bindir: bin\n"
        "cert_chain: []\n"
        "date: 2024-01-01 00:00:00.000000000 Z\n"
        "dependencies: []\n"
        "description: matrix upstream gem\n"
        "email:\n"
        "executables: []\n"
        "extensions: []\n"
        "extra_rdoc_files: []\n"
        "files:\n- lib/%s.rb\n"
        "homepage:\n"
        "licenses: []\n"
        "metadata: {}\n"
        "post_install_message:\n"
        "rdoc_options: []\n"
        "require_paths:\n- lib\n"
        "required_ruby_version: !ruby/object:Gem::Requirement\n"
        "  requirements:\n  - - \">=\"\n    - !ruby/object:Gem::Version\n      version: '0'\n"
        "required_rubygems_version: !ruby/object:Gem::Requirement\n"
        "  requirements:\n  - - \">=\"\n    - !ruby/object:Gem::Version\n      version: '0'\n"
        "requirements: []\n"
        "rubygems_version: 3.0.0\n"
        "signing_key:\n"
        "specification_version: 4\n"
        "summary: matrix upstream gem\n"
        "test_files: []\n"
    ) % (name, name.replace("-", "_"))


def tar_bytes(entries):
    raw = io.BytesIO()
    with tarfile.open(fileobj=raw, mode="w") as tar:
        for path, data in entries:
            info = tarfile.TarInfo(path)
            info.size = len(data)
            info.mtime = 0
            info.mode = 0o644
            tar.addfile(info, io.BytesIO(data))
    return raw.getvalue()


def gz(data):
    out = io.BytesIO()
    with gzip.GzipFile(fileobj=out, mode="wb", mtime=0) as g:
        g.write(data)
    return out.getvalue()


def gem(name):
    lib = name.replace("-", "_")
    data = gz(tar_bytes([("lib/%s.rb" % lib, ('MXUP = "upstream"\n').encode())]))
    return tar_bytes([("metadata.gz", gz(metadata(name).encode())), ("data.tar.gz", data)])


def info(name):
    return ("---\n1.0.0 |checksum:%s\n" % hashlib.sha256(gem(name)).hexdigest()).encode()


def versions():
    lines = "".join("%s 1.0.0 %s\n" % (n, hashlib.md5(info(n)).hexdigest()) for n in NAMES)
    return ("created_at: 2024-01-01T00:00:00Z\n---\n" + lines).encode()


def names():
    return ("---\n" + "".join(n + "\n" for n in NAMES)).encode()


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
        if path == "/versions":
            return self.send(200, versions(), "text/plain", head)
        if path == "/names":
            return self.send(200, names(), "text/plain", head)
        if path.startswith("/info/") and path[len("/info/"):] in NAMES:
            return self.send(200, info(path[len("/info/"):]), "text/plain", head)
        if path.startswith("/gems/") and path.endswith("-1.0.0.gem"):
            name = path[len("/gems/"):-len("-1.0.0.gem")]
            if name in NAMES:
                return self.send(200, gem(name), "application/octet-stream", head)
        self.send(404, b"not found", "text/plain", head)

    def do_GET(self):
        self.serve()

    def do_HEAD(self):
        self.serve(head=True)


ThreadingHTTPServer(("0.0.0.0", PORT), Handler).serve_forever()
