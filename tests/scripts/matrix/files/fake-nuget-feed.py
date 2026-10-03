#!/usr/bin/env python3
"""Throwaway NuGet v3 feed for the matrix. The service index and the flat
container are on one port (the "index host"); registration and search are on a
SECOND port (like nuget.org's separate hosts), so a mirror must not send its
credential there. Every request is recorded with whether it carried an
Authorization header. Standard library only.

  fake-nuget-feed.py INDEX_PORT OTHER_PORT ID [ID...]

Two independent feeds share the ports, told apart by the first path segment:
  /m/...  open
  /c/...  the index host answers 401 unless Basic mxuser:matrix-upstream-secret

index port:
  GET /<ns>/v3/index.json
  GET /<ns>/flat/<lowerid>/index.json                       {"versions": ["1.0.0"]}
  GET /<ns>/flat/<lowerid>/1.0.0/<lowerid>.1.0.0.nupkg      a one-file package
  GET /<ns>/flat/<lowerid>/1.0.0/<lowerid>.nuspec
  GET /__requests                                           recorded requests
  PUT /__hosts                                              body {"index": url, "other": url}
other port:
  GET /<ns>/reg/<lowerid>/index.json                        registration index
  GET /<ns>/search?q=...                                    search result
Anything else is a 404.
"""
import base64
import io
import json
import sys
import threading
import zipfile
from http.server import BaseHTTPRequestHandler, ThreadingHTTPServer
from urllib.parse import parse_qs, urlparse

INDEX_PORT = int(sys.argv[1])
OTHER_PORT = int(sys.argv[2])
IDS = {i.lower(): i for i in sys.argv[3:]}
SEEN = []
CONFIG = {"index": "", "other": ""}
CRED = "Basic " + base64.b64encode(b"mxuser:matrix-upstream-secret").decode()


def nuspec(pid):
    return (
        '<?xml version="1.0"?>\n<package xmlns="http://schemas.microsoft.com/packaging/2013/05/nuspec.xsd">'
        "<metadata><id>%s</id><version>1.0.0</version><authors>upstream</authors>"
        "<description>upstream fixture</description></metadata></package>\n" % pid
    ).encode()


def nupkg(pid):
    out = io.BytesIO()
    with zipfile.ZipFile(out, "w") as z:
        z.writestr(zipfile.ZipInfo("%s.nuspec" % pid, (2020, 1, 1, 0, 0, 0)), nuspec(pid))
        z.writestr(zipfile.ZipInfo("lib/net8.0/_._", (2020, 1, 1, 0, 0, 0)), b"")
    return out.getvalue()


def service_index(ns):
    i, o = CONFIG["index"], CONFIG["other"]
    res = [
        {"@id": "%s/%s/flat/" % (i, ns), "@type": "PackageBaseAddress/3.0.0"},
        {"@id": "%s/%s/reg/" % (o, ns), "@type": "RegistrationsBaseUrl"},
        {"@id": "%s/%s/search" % (o, ns), "@type": "SearchQueryService"},
        {"@id": "%s/%s/publish" % (i, ns), "@type": "PackagePublish/2.0.0"},
        {"@id": "https://example.invalid/sig", "@type": "RepositorySignatures/4.7.0"},
    ]
    return {"version": "3.0.0", "resources": res}


def registration(ns, lid):
    o, i = CONFIG["other"], CONFIG["index"]
    pid = IDS[lid]
    root = "%s/%s/reg/%s" % (o, ns, lid)
    leaf = {
        "@id": "%s/1.0.0.json" % root,
        "@type": "Package",
        "catalogEntry": {"@id": "%s/catalog/1.0.0.json" % root, "id": pid, "version": "1.0.0", "listed": True},
        "packageContent": "%s/%s/flat/%s/1.0.0/%s.1.0.0.nupkg" % (i, ns, lid, lid),
        "registration": "%s/index.json" % root,
    }
    return {
        "@id": "%s/index.json" % root,
        "count": 1,
        "items": [{
            "@id": "%s/page/1.0.0/1.0.0.json" % root, "@type": "catalog:CatalogPage", "count": 1,
            "lower": "1.0.0", "upper": "1.0.0", "parent": "%s/index.json" % root, "items": [leaf],
        }],
    }


def search(ns, q):
    o = CONFIG["other"]
    rows = []
    for lid, pid in sorted(IDS.items()):
        if q.lower() in lid:
            root = "%s/%s/reg/%s" % (o, ns, lid)
            rows.append({
                "@id": "%s/index.json" % root, "id": pid, "version": "1.0.0",
                "versions": [{"version": "1.0.0", "@id": "%s/1.0.0.json" % root}],
            })
    return {"totalHits": len(rows), "data": rows}


class Handler(BaseHTTPRequestHandler):
    def log_message(self, *args):
        pass

    def reply(self, code, body=b"", ctype="application/json", headers=None):
        self.send_response(code)
        self.send_header("Content-Type", ctype)
        self.send_header("Content-Length", str(len(body)))
        for k, v in (headers or {}).items():
            self.send_header(k, v)
        self.end_headers()
        if self.command != "HEAD":
            self.wfile.write(body)

    def record(self, ns, port):
        auth = "yes" if self.headers.get("Authorization") else "no"
        SEEN.append("%s %s %s %s auth=%s" % (port, ns, self.command, self.path, auth))

    def do_PUT(self):
        n = int(self.headers.get("Content-Length", 0))
        body = self.rfile.read(n)
        if self.path == "/__hosts" and self.server.server_port == INDEX_PORT:
            CONFIG.update(json.loads(body))
            return self.reply(204)
        self.reply(404)

    def do_HEAD(self):
        self.do_GET()

    def do_GET(self):
        u = urlparse(self.path)
        if u.path == "/__requests":
            return self.reply(200, json.dumps(SEEN).encode())
        parts = u.path.strip("/").split("/")
        ns = parts[0] if parts else ""
        if ns not in ("m", "c"):
            return self.reply(404)
        rest = parts[1:]
        if self.server.server_port == INDEX_PORT:
            self.record(ns, "index")
            if ns == "c" and self.headers.get("Authorization") != CRED:
                return self.reply(401, b"unauthorized", "text/plain", {"WWW-Authenticate": 'Basic realm="fake"'})
            if rest == ["v3", "index.json"]:
                return self.reply(200, json.dumps(service_index(ns)).encode())
            if len(rest) >= 3 and rest[0] == "flat" and rest[1] in IDS:
                lid = rest[1]
                if rest[2:] == ["index.json"]:
                    return self.reply(200, json.dumps({"versions": ["1.0.0"]}).encode())
                if rest[2:] == ["1.0.0", "%s.1.0.0.nupkg" % lid]:
                    return self.reply(200, nupkg(IDS[lid]), "application/octet-stream")
                if rest[2:] == ["1.0.0", "%s.nuspec" % lid]:
                    return self.reply(200, nuspec(IDS[lid]), "application/xml")
            return self.reply(404)
        self.record(ns, "other")
        if len(rest) == 3 and rest[0] == "reg" and rest[1] in IDS and rest[2] == "index.json":
            return self.reply(200, json.dumps(registration(ns, rest[1])).encode())
        if rest == ["search"]:
            q = parse_qs(u.query).get("q", [""])[0]
            return self.reply(200, json.dumps(search(ns, q)).encode())
        self.reply(404)


def serve(port):
    ThreadingHTTPServer(("0.0.0.0", port), Handler).serve_forever()


threading.Thread(target=serve, args=(OTHER_PORT,), daemon=True).start()
serve(INDEX_PORT)
