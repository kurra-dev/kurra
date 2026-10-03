package api

// This file exists only to give swag something to hang @Router annotations
// on for the OCI Distribution Spec surface: Docker registries (hosted by
// internal/ocihosted, or mirrors, oci.go's ociMirrorHandler), served on their
// registry hostname by NewOCIHostHandler, plus Helm upstream mirrors and
// tenant-hosted virtual Helm-OCI registries (enterprise/helmvirtual/oci.go's
// helmRegistryOCIHandler). Each dispatches every verb on a repo through one
// internal handler (method + path switch), matched to a real gin route only as
// `Any("/*rest", ...)` / `Any("/v2/*rest", ...)` on a per-Host-header engine
// — there's no single static path swag can annotate directly the way every
// other ecosystem's routes work. These doc-only stubs are never called.
//
// The spec at https://github.com/opencontainers/distribution-spec is the
// source of truth for exact semantics. A hosted Docker registry implements
// pushes, mounts, chunked uploads, tags, referrers and deletes; a Docker mirror is a
// pull-through cache; Helm upstream mirrors are pull-through, plus `helm push`
// on a virtual registry.

// @Summary		OCI distribution API version check
// @Description	Served on the registry hostname of a Docker registry (`<slug>.<registry base domain>`),
// @Description	a Helm upstream mirror hostname, or a tenant-hosted virtual Helm-OCI registry
// @Description	hostname, never on kurra's own primary host. An unauthenticated request is answered 401
// @Description	with a bearer challenge whose realm is the same host's `/v2/token`.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Success		200	"API version 2 supported"
// @Failure		401	"missing or invalid token; WWW-Authenticate carries the bearer challenge"
// @Router			/v2/ [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocProbe() {}

// @Summary		Exchange credentials for a bearer token
// @Description	The distribution-spec token endpoint a 401 challenge points at. Send the kurra token as a
// @Description	bearer token or as the password of HTTP Basic (what `docker login` stores for the host);
// @Description	it is echoed back as the registry token. The token must belong to the tenant that owns
// @Description	the registry, and needs no pull or push permission, so a token that can only push can
// @Description	still log in.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Success		200	{object}	object	"{token, access_token, token_type, expires_in, issued_at}"
// @Failure		401	"missing or invalid token"
// @Router			/v2/token [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocToken() {}

// @Summary		Pull a manifest or image index
// @Description	Served on a Docker registry hostname, a Helm upstream mirror hostname, or a
// @Description	tenant-hosted virtual Helm-OCI registry hostname, never on kurra's own primary
// @Description	host. Needs the `oci:pull` permission on a Docker registry.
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
// @Description	Served on a hosted Docker registry hostname or a tenant-hosted virtual Helm-OCI
// @Description	registry hostname, never on kurra's own primary host. A hosted Docker registry needs
// @Description	the `oci:push` permission and the hosted-registry license; every blob and child
// @Description	manifest the manifest names must already be in the repository. A mirror is
// @Description	pull-through only and answers 405 `UNSUPPORTED`.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name		path	string	true	"Repository name (may contain slashes)"
// @Param			reference	path	string	true	"Tag or digest"
// @Param			body		body	object	true	"OCI manifest or image index JSON document"
// @Success		201	"created"
// @Failure		403	"DENIED: missing permission or license"
// @Router			/v2/{name}/manifests/{reference} [put]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocManifestPut() {}

// @Summary		Delete a manifest or tag
// @Description	Served on a hosted Docker registry hostname, never on kurra's own primary host.
// @Description	A digest removes the manifest from the repository with every tag pointing at it: it
// @Description	answers 404 at once, its digest cannot be pushed to the repository again, and an
// @Description	administrator can restore it within the registry's retention period. A tag removes
// @Description	only the tag. Needs `oci:push` but not the hosted-registry license. A mirror answers
// @Description	405 `UNSUPPORTED`.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name		path	string	true	"Repository name (may contain slashes)"
// @Param			reference	path	string	true	"Tag or digest"
// @Success		202	"accepted"
// @Failure		403	"DENIED: missing permission"
// @Failure		404	"MANIFEST_UNKNOWN or NAME_UNKNOWN"
// @Router			/v2/{name}/manifests/{reference} [delete]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocManifestDelete() {}

// @Summary		Delete a blob
// @Description	Served on a hosted Docker registry hostname, never on kurra's own primary host.
// @Description	Removes the repository's link to the blob; other repositories keep theirs. Refused
// @Description	with 409 `DENIED` while a manifest of the repository still names the blob, so delete
// @Description	the manifest first. Needs `oci:push` but not the hosted-registry license.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Param			digest	path	string	true	"Content digest, e.g. sha256:..."
// @Success		202	"accepted"
// @Failure		403	"DENIED: missing permission"
// @Failure		404	"BLOB_UNKNOWN or NAME_UNKNOWN"
// @Failure		409	"DENIED: a manifest still names the blob"
// @Router			/v2/{name}/blobs/{digest} [delete]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocBlobDelete() {}

// @Summary		Pull a blob
// @Description	Served on a Docker registry hostname, a Helm upstream mirror hostname, or a
// @Description	tenant-hosted virtual Helm-OCI registry hostname, never on kurra's own primary
// @Description	host. A mirror may 307-redirect to a presigned storage URL instead of streaming the
// @Description	blob directly; a hosted Docker registry streams it and honors `Range`.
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
// @Description	Served on a hosted Docker registry hostname or a tenant-hosted virtual Helm-OCI
// @Description	registry hostname, never on kurra's own primary host. With `?digest=` the body is the
// @Description	whole blob; with `?mount=<digest>&from=<repository>` an existing blob is linked
// @Description	into the repository without a copy. Mirrors don't accept pushes.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Success		202	"Location header carries the upload URL"
// @Success		201	"blob created by a monolithic upload or a mount"
// @Router			/v2/{name}/blobs/uploads/ [post]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocUploadInit() {}

// @Summary		Upload a blob chunk
// @Description	Served on a hosted Docker registry hostname, never on kurra's own primary host.
// @Description	Appends the body to the upload session; `Content-Range` is optional, and an
// @Description	out-of-order chunk is answered 416 with the committed `Range`.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Param			uuid	path	string	true	"Upload session ID from the init step"
// @Success		202	"chunk accepted; Range carries the committed offset"
// @Router			/v2/{name}/blobs/uploads/{uuid} [patch]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocUploadChunk() {}

// @Summary		Complete a blob upload
// @Description	Served on a hosted Docker registry hostname or a tenant-hosted virtual Helm-OCI
// @Description	registry hostname, never on kurra's own primary host. Mirror upstreams don't accept
// @Description	pushes.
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
// @Description	Served on a Docker registry hostname, a Helm upstream mirror hostname, or a
// @Description	tenant-hosted virtual Helm-OCI registry hostname, never on kurra's own primary
// @Description	host. A hosted Docker registry lists in byte order and supports `n` and `last`.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name	path	string	true	"Repository name (may contain slashes)"
// @Success		200	{object}	object	"{name, tags: [...]}"
// @Router			/v2/{name}/tags/list [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocTagsList() {}

// @Summary		List referrers of a digest
// @Description	Served on a hosted Docker registry hostname, never on kurra's own primary host.
// @Description	Returns an image index of the manifests whose `subject` is the digest, filtered by
// @Description	`artifactType` when given.
// @Tags			oci-distribution-spec
// @Security		BearerAuth
// @Param			name			path	string	true	"Repository name (may contain slashes)"
// @Param			digest			path	string	true	"Subject digest, e.g. sha256:..."
// @Param			artifactType	query	string	false	"Only manifests of this artifact type"
// @Success		200	{object}	object	"OCI image index"
// @Router			/v2/{name}/referrers/{digest} [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func ociDocReferrers() {}
