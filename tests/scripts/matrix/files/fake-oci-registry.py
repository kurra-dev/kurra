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

Each REPO holds one single-layer image tagged v1. A REPO written <repo>+att is
published as BuildKit publishes with attestations: v1 is an index of a
linux/amd64 and a linux/arm64 image, each with an attestation manifest whose
layer is a SLSA v1 provenance statement (with a Dockerfile), and the index and
its descriptors carry the OCI base image and source annotations.

index port:
GET  /v2/<repo>/manifests/<tag|digest>   401 + Bearer challenge without a token
GET  /v2/<repo>/blobs/<digest>           307 to the files host
GET  /token                             anonymous or credentialed token
GET  /__requests                         JSON list of "port METHOD path auth=none|basic|bearer-anon|bearer-cred"
GET  /__digests/<repo>                   JSON {"index": d, "amd64": d, "arm64": d, "att-amd64": d, "att-arm64": d}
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
INDEX_TYPE = "application/vnd.oci.image.index.v1+json"
DOCKERFILE = b"FROM alpine:3.23\nRUN echo built for the matrix\n"
SOURCE = "https://github.com/kurra-dev/matrix"
COMMIT = "0123456789abcdef0123456789abcdef01234567"
BASE_DIGEST = "sha256:" + "a" * 64
SEEN = []
CONFIG = {"files_base": ""}
LOCK = threading.Lock()


def digest(data):
    return "sha256:" + hashlib.sha256(data).hexdigest()


def build_image(repo, arch="amd64"):
    buf = io.BytesIO()
    with tarfile.open(fileobj=buf, mode="w") as tar:
        payload = ("hello from " + repo + "\n").encode()
        info = tarfile.TarInfo("hello.txt")
        info.size = len(payload)
        info.mtime = 0
        tar.addfile(info, io.BytesIO(payload))
    layer = buf.getvalue()
    config = json.dumps(
        {"architecture": arch, "os": "linux", "rootfs": {"type": "layers", "diff_ids": [digest(layer)]}}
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
    return {"blobs": [layer, config], "manifest": manifest}


def provenance(repo, arch, platform_digest):
    """A BuildKit SLSA v1 provenance statement for one platform image."""
    return json.dumps(
        {
            "_type": "https://in-toto.io/Statement/v1",
            "predicateType": "https://slsa.dev/provenance/v1",
            "subject": [{"name": "pkg:docker/%s@v1?platform=linux%%2F%s" % (repo, arch), "digest": {"sha256": platform_digest[7:]}}],
            "predicate": {
                "buildDefinition": {
                    "buildType": "https://github.com/moby/buildkit/blob/master/docs/attestations/slsa-definitions.md",
                    "externalParameters": {
                        "configSource": {"uri": SOURCE + ".git#refs/heads/main", "digest": {"sha1": COMMIT}, "path": "Dockerfile"},
                        "request": {"frontend": "gateway.v0", "args": {"source": "docker/dockerfile:1"}},
                    },
                    "resolvedDependencies": [
                        {"uri": "pkg:docker/docker/dockerfile@1", "digest": {"sha256": "b" * 64}},
                        {"uri": "pkg:docker/alpine@3.23?platform=linux%%2F%s" % arch, "digest": {"sha256": BASE_DIGEST[7:]}},
                    ],
                },
                "runDetails": {
                    "builder": {"id": SOURCE + "/actions/runs/1"},
                    "metadata": {"buildkit_metadata": {"source": {"infos": [
                        {"filename": "Dockerfile", "language": "Dockerfile", "data": base64.b64encode(DOCKERFILE).decode()}
                    ]}}},
                },
            },
        },
        sort_keys=True,
    ).encode()


def build_attested(repo):
    """An index of two platform images, each with an attestation manifest."""
    blobs, manifests, descriptors, digests = [], {}, [], {}
    for arch in ("amd64", "arm64"):
        img = build_image(repo, arch)
        pd = digest(img["manifest"])
        blobs += img["blobs"]
        manifests[pd] = (img["manifest"], MANIFEST_TYPE)
        stmt = provenance(repo, arch, pd)
        att_config = b'{"architecture":"unknown","os":"unknown","config":{},"rootfs":{"type":"layers","diff_ids":[]}}'
        att = json.dumps(
            {
                "schemaVersion": 2,
                "mediaType": MANIFEST_TYPE,
                "config": {"mediaType": "application/vnd.oci.image.config.v1+json", "digest": digest(att_config), "size": len(att_config)},
                "layers": [{
                    "mediaType": "application/vnd.in-toto+json", "digest": digest(stmt), "size": len(stmt),
                    "annotations": {"in-toto.io/predicate-type": "https://slsa.dev/provenance/v1"},
                }],
            },
            sort_keys=True,
        ).encode()
        ad = digest(att)
        blobs += [stmt, att_config]
        manifests[ad] = (att, MANIFEST_TYPE)
        digests[arch], digests["att-" + arch] = pd, ad
        descriptors.append({
            "mediaType": MANIFEST_TYPE, "digest": pd, "size": len(img["manifest"]),
            "platform": {"architecture": arch, "os": "linux"},
            "annotations": {"org.opencontainers.image.base.name": "alpine:3.23", "org.opencontainers.image.base.digest": BASE_DIGEST},
        })
        descriptors.append({
            "mediaType": MANIFEST_TYPE, "digest": ad, "size": len(att),
            "platform": {"architecture": "unknown", "os": "unknown"},
            "annotations": {"vnd.docker.reference.type": "attestation-manifest", "vnd.docker.reference.digest": pd},
        })
    index = json.dumps(
        {
            "schemaVersion": 2,
            "mediaType": INDEX_TYPE,
            "manifests": descriptors,
            "annotations": {"org.opencontainers.image.source": SOURCE, "org.opencontainers.image.revision": COMMIT},
        },
        sort_keys=True,
    ).encode()
    digests["index"] = digest(index)
    manifests[digest(index)] = (index, INDEX_TYPE)
    return {"blobs": blobs, "manifests": manifests, "tag": digest(index), "digests": digests}


def build_repo(arg):
    """One repository: its blobs, its manifests by digest and the digest v1 names."""
    if arg.endswith("+att"):
        return arg[:-4], build_attested(arg[:-4])
    img = build_image(arg)
    d = digest(img["manifest"])
    return arg, {"blobs": img["blobs"], "manifests": {d: (img["manifest"], MANIFEST_TYPE)}, "tag": d, "digests": {}}


IMAGES = dict(build_repo(arg) for arg in REPOS)
BLOBS = {}
for _img in IMAGES.values():
    for _b in _img["blobs"]:
        BLOBS[digest(_b)] = _b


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
        if self.port == "index" and path.startswith("/__digests/"):
            img = IMAGES.get(path[len("/__digests/"):])
            return self.send(200, json.dumps(img["digests"]).encode(), head=head) if img else self.send(404)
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
        if kind == "manifests":
            d = img["tag"] if ref == "v1" else ref
            if d in img["manifests"]:
                body, ctype = img["manifests"][d]
                return self.send(200, body, ctype, head, {"Docker-Content-Digest": d})
        if kind == "blobs" and ref in BLOBS:
            return self.send(307, b"", "text/plain", head, {"Location": "%s/blob/%s" % (CONFIG["files_base"], ref)})
        return self.send(404, b'{"errors":[{"code":"MANIFEST_UNKNOWN"}]}')


def serve(port, label):
    cls = type("H" + label, (Handler,), {"port": label})
    ThreadingHTTPServer(("0.0.0.0", port), cls).serve_forever()


threading.Thread(target=serve, args=(FILES_PORT, "files"), daemon=True).start()
serve(INDEX_PORT, "index")
