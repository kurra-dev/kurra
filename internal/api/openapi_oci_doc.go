package api

// This file exists only to give swag something to hang @Router annotations
// on for the OCI Distribution Spec surface (docker/helm mirror upstreams —
// oci.go's ociMirrorHandler — and tenant-hosted virtual Helm-OCI registries
// — helmregistry_oci.go's helmRegistryOCIHandler). Both dispatch every verb
// on a repo through one internal handler (method + ociParsePath switch, see
// oci.go's ociKind), matched to a real gin route only as
// `Any("/*rest", ...)` / `Any("/v2/*rest", ...)` on a per-Host-header engine
// (NewHostRouter) — there's no single static path swag can annotate
// directly the way every other ecosystem's routes work. These doc-only
// stubs are never called; see the architecture doc for why.
//
// The spec at https://github.com/opencontainers/distribution-spec is the
// source of truth for exact semantics; what's below is cachegate's own
// subset (a pull-through cache plus `helm push`, not a full registry).

// @Summary		OCI distribution API version check
// @Description	Served on any tenant-configured docker/helm mirror hostname, or any
// @Description	tenant-hosted virtual Helm-OCI registry hostname (Host-header
// @Description	dispatched — see NewHostRouter) — never on cachegate's own host.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Success		200	"API version 2 supported"
// @Router			/v2/ [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocProbe() {}

// @Summary		Pull a manifest or image index
// @Description	Served on any tenant-configured docker/helm mirror hostname, or any
// @Description	tenant-hosted virtual Helm-OCI registry hostname (Host-header
// @Description	dispatched — see NewHostRouter) — never on cachegate's own host.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name		path	string	true	"Repository name (may contain slashes)"
// @Param			reference	path	string	true	"Tag or digest"
// @Success		200	{object}	object	"OCI manifest or image index JSON document"
// @Failure		404	{string}	string	"manifest not found"
// @Router			/v2/{name}/manifests/{reference} [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocManifestGet() {}

// @Summary		Push a manifest or image index
// @Description	Served on any tenant-configured docker/helm mirror hostname, or any
// @Description	tenant-hosted virtual Helm-OCI registry hostname (Host-header
// @Description	dispatched — see NewHostRouter) — never on cachegate's own host. Only
// @Description	the tenant-hosted virtual case actually accepts a push; a mirror
// @Description	upstream is pull-through only.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name		path	string	true	"Repository name (may contain slashes)"
// @Param			reference	path	string	true	"Tag or digest"
// @Param			body		body	object	true	"OCI manifest or image index JSON document"
// @Success		201	"created"
// @Router			/v2/{name}/manifests/{reference} [put]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocManifestPut() {}

// @Summary		Pull a blob
// @Description	Served on any tenant-configured docker/helm mirror hostname, or any
// @Description	tenant-hosted virtual Helm-OCI registry hostname (Host-header
// @Description	dispatched — see NewHostRouter) — never on cachegate's own host. May
// @Description	307-redirect to a presigned storage URL instead of streaming.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Param			digest	path	string	true	"Content digest, e.g. sha256:..."
// @Success		200	{file}		binary
// @Failure		307	"redirect to a presigned storage URL"
// @Failure		404	{string}	string	"blob not found"
// @Router			/v2/{name}/blobs/{digest} [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocBlobGet() {}

// @Summary		Start a blob upload
// @Description	Served on any tenant-hosted virtual Helm-OCI registry hostname
// @Description	(Host-header dispatched — see NewHostRouter) — never on cachegate's own
// @Description	host. Mirror upstreams don't accept pushes.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Success		202	"Location header carries the upload URL"
// @Router			/v2/{name}/blobs/uploads/ [post]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocUploadInit() {}

// @Summary		Complete a blob upload
// @Description	Served on any tenant-hosted virtual Helm-OCI registry hostname
// @Description	(Host-header dispatched — see NewHostRouter) — never on cachegate's own
// @Description	host. Mirror upstreams don't accept pushes.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Param			uuid	path	string	true	"Upload session ID from the init step"
// @Param			digest	query	string	true	"Expected content digest, e.g. sha256:..."
// @Success		201	"created"
// @Router			/v2/{name}/blobs/uploads/{uuid} [put]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocUploadFinalize() {}

// @Summary		List tags
// @Description	Served on any tenant-configured docker/helm mirror hostname, or any
// @Description	tenant-hosted virtual Helm-OCI registry hostname (Host-header
// @Description	dispatched — see NewHostRouter) — never on cachegate's own host.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Success		200	{object}	object	"{name, tags: [...]}"
// @Router			/v2/{name}/tags/list [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocTagsList() {}
