package api

// Doc-only stubs for the Terraform mirror archive routes that share
// terraformMirrorArchiveHandler with the provider zip route: each route has
// its own path parameters, which one annotation block can't describe. These
// stubs are never called.

// @Summary		Fetch a provider's SHA256SUMS from a Terraform mirror
// @Description	Authenticated by the signed URL in enc, like the provider zip route. Always streamed through kurra,
// @Description	whatever the registry's delivery mode.
// @Tags			terraform
// @Param			namespace	path	string	true	"Namespace"
// @Param			type		path	string	true	"Provider type"
// @Param			version		path	string	true	"Version"
// @Param			enc			path	string	true	"Signed upstream download URL"
// @Success		200	{file}		binary
// @Failure		401	{string}	string	"invalid or expired archive token"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, or its credential could not be resolved"
// @Router			/terraform/providers/v1/archive/{namespace}/{type}/{version}/shasums/{enc} [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func terraformDocMirrorShasums() {}

// @Summary		Fetch a provider's SHA256SUMS signature from a Terraform mirror
// @Description	Authenticated by the signed URL in enc, like the provider zip route. Always streamed through kurra,
// @Description	whatever the registry's delivery mode.
// @Tags			terraform
// @Param			namespace	path	string	true	"Namespace"
// @Param			type		path	string	true	"Provider type"
// @Param			version		path	string	true	"Version"
// @Param			enc			path	string	true	"Signed upstream download URL"
// @Success		200	{file}		binary
// @Failure		401	{string}	string	"invalid or expired archive token"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, or its credential could not be resolved"
// @Router			/terraform/providers/v1/archive/{namespace}/{type}/{version}/signature/{enc} [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func terraformDocMirrorSignature() {}

// @Summary		Fetch a module archive of a Terraform mirror
// @Description	Authenticated by the signed URL in enc, issued by the module download endpoint.
// @Tags			terraform
// @Param			namespace	path	string	true	"Namespace"
// @Param			name		path	string	true	"Module name"
// @Param			system		path	string	true	"Module target system"
// @Param			version		path	string	true	"Version"
// @Param			enc			path	string	true	"Signed upstream download URL"
// @Success		200	{file}		binary
// @Failure		307	"a GET on a registry whose delivery mode is redirect: Location is a short-lived presigned storage URL (Cache-Control no-store)"
// @Failure		401	{string}	string	"invalid or expired archive token"
// @Failure		403	{object}	object	"{errors: [message]}: namespace reserved by a hosted registry"
// @Failure		502	{object}	object	"{errors: [message]}: upstream unavailable, or its credential could not be resolved"
// @Router			/terraform/modules/v1/archive/{namespace}/{name}/{system}/{version}/{enc} [get]
//
//nolint:unused // doc-only stub for swag, never called — see file doc comment.
func terraformDocMirrorModule() {}
