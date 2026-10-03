#!/usr/bin/env python3
"""Throwaway Maven repository for the matrix: an index on one port (under the
base path /repo) and the jar files on a SECOND port, so a mirror's redirect
handling is exercised. Serves release 1.0 of each artifact named on the
command line, records every request (with whether it carried the expected
Authorization header) and answers 404 for anything else. Standard library
only.

  fake-maven-repo.py INDEX_PORT FILES_PORT USER:SECRET GROUP:ARTIFACT[:auth] ...

An artifact marked ":auth" answers 401 on the index port unless the request
carries Basic USER:SECRET.

index port:
GET /repo/<group path>/<artifact>/maven-metadata.xml[.sha1]
GET /repo/<group path>/<artifact>/1.0/<artifact>-1.0.pom[.sha1]
GET /repo/<group path>/<artifact>/1.0/<artifact>-1.0.jar     302 to the files port
GET /__requests                  JSON list of "HOST METHOD path auth=ok|bad|no"
PUT /__files_base                body: the files host's base URL as the mirror reaches it
files port:
GET /files/<group path>/<artifact>/1.0/<artifact>-1.0.jar
"""
import base64
import hashlib
import io
import json
import sys
import threading
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer

INDEX_PORT = int(sys.argv[1])
FILES_PORT = int(sys.argv[2])
EXPECTED = "Basic " + base64.b64encode(sys.argv[3].encode()).decode()
ARTIFACTS = {}
for spec in sys.argv[4:]:
    parts = spec.split(":")
    ARTIFACTS[(parts[0], parts[1])] = len(parts) > 2 and parts[2] == "auth"
SEEN = []
CONFIG = {"files_base": ""}
BASE = "/repo"


def jar(group, artifact):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as z:
        info = zipfile.ZipInfo("META-INF/MANIFEST.MF", (2020, 1, 1, 0, 0, 0))
        z.writestr(info, "Manifest-Version: 1.0\nBuilt-By: upstream %s:%s\n" % (group, artifact))
    return out.getvalue()


def pom(group, artifact):
    return (
        "<project><modelVersion>4.0.0</modelVersion><groupId>%s</groupId>"
        "<artifactId>%s</artifactId><version>1.0</version></project>" % (group, artifact)
    ).encode()


def metadata(group, artifact):
    return (
        "<metadata><groupId>%s</groupId><artifactId>%s</artifactId><versioning>"
        "<latest>1.0</latest><release>1.0</release><versions><version>1.0</version></versions>"
        "<lastUpdated>20200101000000</lastUpdated></versioning></metadata>" % (group, artifact)
    ).encode()


def lookup(rest):
    """Map a path below the base to (group, artifact, kind) or None."""
    for (group, artifact) in ARTIFACTS:
        prefix = "%s/%s/" % (group.replace(".", "/"), artifact)
        if not rest.startswith(prefix):
            continue
        tail = rest[len(prefix):]
        if tail == "maven-metadata.xml":
            return group, artifact, "metadata"
        if tail == "1.0/%s-1.0.pom" % artifact:
            return group, artifact, "pom"
        if tail == "1.0/%s-1.0.jar" % artifact:
            return group, artifact, "jar"
    return None


def body_of(group, artifact, kind):
    return {"metadata": metadata, "pom": pom, "jar": jar}[kind](group, artifact)


class Index(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def send(self, status, body=b"", ctype="text/plain", head=False, extra=None):
        self.send_response(status)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        for k, v in (extra or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if not head:
            self.wfile.write(body)

    def serve(self, head=False):
        path = self.path.split("?")[0]
        got = self.headers.get("Authorization")
        auth = "no" if got is None else ("ok" if got == EXPECTED else "bad")
        if path == "/__requests":
            return self.send(200, json.dumps(SEEN).encode(), "application/json", head)
        SEEN.append("index %s %s auth=%s" % (self.command, path, auth))
        if not path.startswith(BASE + "/"):
            return self.send(404, b"not found", head=head)
        rest = path[len(BASE) + 1:]
        digest = None
        if rest.endswith(".sha1"):
            rest, digest = rest[:-5], "sha1"
        hit = lookup(rest)
        if hit is None:
            return self.send(404, b"not found", head=head)
        group, artifact, kind = hit
        if ARTIFACTS[(group, artifact)] and auth != "ok":
            return self.send(401, b"unauthorized", head=head, extra={"WWW-Authenticate": 'Basic realm="fake"'})
        data = body_of(group, artifact, kind)
        if digest:
            return self.send(200, hashlib.sha1(data).hexdigest().encode(), head=head)
        if kind == "jar" and CONFIG["files_base"]:
            return self.send(302, b"", head=head, extra={"Location": "%s/files/%s" % (CONFIG["files_base"], rest)})
        ctype = "application/xml" if kind != "jar" else "application/java-archive"
        return self.send(200, data, ctype, head)

    def do_GET(self):
        self.serve()

    def do_HEAD(self):
        self.serve(head=True)

    def do_PUT(self):
        length = int(self.headers.get("Content-Length") or 0)
        body = self.rfile.read(length).decode()
        if self.path == "/__files_base":
            CONFIG["files_base"] = body.strip()
            return self.send(200, b"ok")
        self.send(405, b"read-only")


class Files(Index):
    def serve(self, head=False):
        path = self.path.split("?")[0]
        got = self.headers.get("Authorization")
        auth = "no" if got is None else ("ok" if got == EXPECTED else "bad")
        SEEN.append("files %s %s auth=%s" % (self.command, path, auth))
        if path.startswith("/files/"):
            hit = lookup(path[len("/files/"):])
            if hit and hit[2] == "jar":
                return self.send(200, jar(hit[0], hit[1]), "application/java-archive", head)
        self.send(404, b"not found", head=head)


threading.Thread(target=lambda: ThreadingHTTPServer(("0.0.0.0", FILES_PORT), Files).serve_forever(), daemon=True).start()
ThreadingHTTPServer(("0.0.0.0", INDEX_PORT), Index).serve_forever()
