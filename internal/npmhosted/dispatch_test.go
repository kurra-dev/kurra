package npmhosted

import (
	"encoding/json"
	"errors"
	"net/http"
	"testing"

	"github.com/kurra-dev/kurra/internal/rbac"
)

// The request shapes npm 11 sends for each command, with a scoped and an
// unscoped package. A scope is sent as "@scope%2fname"; the same name with a
// plain "/" is the same package.
func TestParseWritePath(t *testing.T) {
	const rev = "3-0123456789abcdef"
	tests := []struct {
		name    string
		method  string
		path    string
		want    writeRoute
		wantErr error
	}{
		{"publish", http.MethodPut, "left-pad", writeRoute{kind: routePackage, name: "left-pad"}, nil},
		{"publish scoped, encoded", http.MethodPut, "@acme%2fwidget", writeRoute{kind: routePackage, name: "@acme/widget"}, nil},
		{"publish scoped, encoded lower and upper case", http.MethodPut, "@acme%2Fwidget", writeRoute{kind: routePackage, name: "@acme/widget"}, nil},
		{"publish scoped, plain slash", http.MethodPut, "@acme/widget", writeRoute{kind: routePackage, name: "@acme/widget"}, nil},

		{"-rev PUT", http.MethodPut, "left-pad/-rev/" + rev, writeRoute{kind: routeRev, name: "left-pad", rev: rev}, nil},
		{"-rev PUT scoped, encoded", http.MethodPut, "@acme%2fwidget/-rev/" + rev, writeRoute{kind: routeRev, name: "@acme/widget", rev: rev}, nil},
		{"-rev PUT scoped, plain slash", http.MethodPut, "@acme/widget/-rev/" + rev, writeRoute{kind: routeRev, name: "@acme/widget", rev: rev}, nil},

		{"unpublish whole", http.MethodDelete, "left-pad/-rev/" + rev, writeRoute{kind: routeRev, name: "left-pad", rev: rev}, nil},
		{"unpublish whole scoped, encoded", http.MethodDelete, "@acme%2fwidget/-rev/" + rev, writeRoute{kind: routeRev, name: "@acme/widget", rev: rev}, nil},
		{"unpublish whole scoped, plain slash", http.MethodDelete, "@acme/widget/-rev/" + rev, writeRoute{kind: routeRev, name: "@acme/widget", rev: rev}, nil},

		{"tarball acknowledgement", http.MethodDelete, "left-pad/-/left-pad-1.0.0.tgz/-rev/" + rev, writeRoute{kind: routeTarballRev, name: "left-pad", rev: rev}, nil},
		{"tarball acknowledgement scoped, encoded", http.MethodDelete, "@acme%2fwidget/-/widget-1.0.0.tgz/-rev/" + rev, writeRoute{kind: routeTarballRev, name: "@acme/widget", rev: rev}, nil},
		{"tarball acknowledgement scoped, plain slash", http.MethodDelete, "@acme/widget/-/widget-1.0.0.tgz/-rev/" + rev, writeRoute{kind: routeTarballRev, name: "@acme/widget", rev: rev}, nil},
		// The client cuts a prefix off the tarball URL by the length of its
		// default registry's path, so more can come before the name.
		{"tarball acknowledgement with a longer prefix", http.MethodDelete, "npm/main/@acme/widget/-/widget-1.0.0.tgz/-rev/" + rev, writeRoute{kind: routeTarballRev, name: "npm/main/@acme/widget", rev: rev}, nil},
		{"tarball acknowledgement with a cut name", http.MethodDelete, "dget/-/widget-1.0.0.tgz/-rev/" + rev, writeRoute{kind: routeTarballRev, name: "dget", rev: rev}, nil},

		{"dist-tag add", http.MethodPut, "-/package/left-pad/dist-tags/beta", writeRoute{kind: routeDistTag, name: "left-pad", tag: "beta"}, nil},
		{"dist-tag add scoped, encoded", http.MethodPut, "-/package/@acme%2fwidget/dist-tags/beta", writeRoute{kind: routeDistTag, name: "@acme/widget", tag: "beta"}, nil},
		{"dist-tag add scoped, plain slash", http.MethodPut, "-/package/@acme/widget/dist-tags/beta", writeRoute{kind: routeDistTag, name: "@acme/widget", tag: "beta"}, nil},
		{"dist-tag rm", http.MethodDelete, "-/package/left-pad/dist-tags/beta", writeRoute{kind: routeDistTag, name: "left-pad", tag: "beta"}, nil},
		{"dist-tag rm scoped", http.MethodDelete, "-/package/@acme%2fwidget/dist-tags/beta", writeRoute{kind: routeDistTag, name: "@acme/widget", tag: "beta"}, nil},
		{"dist-tag with an encoded tag", http.MethodPut, "-/package/left-pad/dist-tags/release%2Fnext", writeRoute{kind: routeDistTag, name: "left-pad", tag: "release/next"}, nil},
		{"dist-tag without a tag", http.MethodPut, "-/package/left-pad/dist-tags", writeRoute{kind: routeDistTag, name: "left-pad"}, nil},
		{"a tag named like the acknowledgement marker", http.MethodDelete, "-/package/left-pad/dist-tags/-", writeRoute{kind: routeDistTag, name: "left-pad", tag: "-"}, nil},

		{"access", http.MethodPost, "-/package/left-pad/access", writeRoute{kind: routeAccess, name: "left-pad"}, nil},
		{"access scoped", http.MethodPost, "-/package/@acme%2fwidget/access", writeRoute{kind: routeAccess, name: "@acme/widget"}, nil},
		{"access with a sub-path", http.MethodPost, "-/package/@acme%2fwidget/access/token", writeRoute{kind: routeAccess, name: "@acme/widget"}, nil},
		{"access grant", http.MethodPut, "-/team/acme/devs/package", writeRoute{kind: routeAccess}, nil},
		{"access revoke", http.MethodDelete, "-/team/acme/devs/package", writeRoute{kind: routeAccess}, nil},
		{"stage", http.MethodPost, "-/stage/package/left-pad", writeRoute{kind: routeStage, name: "left-pad"}, nil},
		{"stage scoped", http.MethodPost, "-/stage/package/@acme%2fwidget", writeRoute{kind: routeStage, name: "@acme/widget"}, nil},

		{"empty", http.MethodPut, "", writeRoute{}, errUnknownRoute},
		{"trailing junk after -rev", http.MethodPut, "left-pad/-rev/3-abc/extra", writeRoute{}, errUnknownRoute},
		{"version in the path", http.MethodDelete, "left-pad/1.0.0/-rev/3-abc", writeRoute{}, errUnknownRoute},
		{"unknown dash route", http.MethodPut, "-/whoami", writeRoute{}, errUnknownRoute},
		{"scope without a name", http.MethodPut, "@acme", writeRoute{}, errUnknownRoute},
		{"empty scope", http.MethodPut, "@%2fwidget", writeRoute{}, errUnknownRoute},
		{"extra slash in a scoped name", http.MethodPut, "@acme%2fa%2fb", writeRoute{}, errUnknownRoute},
		{"malformed escape", http.MethodPut, "left-pad%zz", writeRoute{}, errUnknownRoute},
		{"traversal", http.MethodPut, "..%2f..%2fetc", writeRoute{}, errInvalidName},
		{"traversal in a scope", http.MethodPut, "@acme%2f..", writeRoute{}, errInvalidName},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			got, err := parseWritePath(tc.method, tc.path)
			if !errors.Is(err, tc.wantErr) {
				t.Fatalf("parseWritePath(%q) error = %v, want %v", tc.path, err, tc.wantErr)
			}
			if err == nil && got != tc.want {
				t.Fatalf("parseWritePath(%q) = %+v, want %+v", tc.path, got, tc.want)
			}
		})
	}
}

// The bodies npm 11 PUTs, classified by shape. The same URL carries
// different commands, and acting on the wrong one removes content.
func TestClassifyPut(t *testing.T) {
	pkg := writeRoute{kind: routePackage, name: "@acme/widget"}
	rev := writeRoute{kind: routeRev, name: "@acme/widget", rev: "3-abc"}
	tests := []struct {
		name    string
		route   writeRoute
		body    string
		want    writeOp
		wantErr bool
	}{
		{
			"publish: _id, name, dist-tags, versions, access and an attachment",
			pkg,
			`{"_id":"@acme/widget","name":"@acme/widget","dist-tags":{"latest":"2.0.0"},"versions":{"2.0.0":{"name":"@acme/widget","version":"2.0.0"}},"access":null,"_attachments":{"@acme/widget-2.0.0.tgz":{"content_type":"application/octet-stream","data":"AAAA","length":3}}}`,
			opPublish, false,
		},
		{
			"publish with a provenance bundle",
			pkg,
			`{"_id":"@acme/widget","name":"@acme/widget","versions":{"2.0.0":{}},"_attachments":{"@acme/widget-2.0.0.tgz":{"data":"AAAA"},"@acme/widget-2.0.0.sigstore":{"data":"{}"}}}`,
			opPublish, false,
		},
		{
			"deprecate: the whole packument with a deprecated field, no attachment",
			pkg,
			`{"_id":"@acme/widget","_rev":"3-abc","name":"@acme/widget","dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{"name":"@acme/widget","version":"1.0.0","deprecated":"use something else"}}}`,
			opDeprecate, false,
		},
		{
			"un-deprecate: an empty message",
			pkg,
			`{"_id":"@acme/widget","_rev":"3-abc","versions":{"1.0.0":{"deprecated":""}}}`,
			opDeprecate, false,
		},
		{
			"star: _id, _rev and users on the package path",
			pkg,
			`{"_id":"@acme/widget","_rev":"3-abc","users":{"alice":true}}`,
			opStar, false,
		},
		{
			"star on a -rev path",
			rev,
			`{"_id":"@acme/widget","_rev":"3-abc","users":{}}`,
			opStar, false,
		},
		{
			"owner add: only _id, _rev and maintainers",
			rev,
			`{"_id":"@acme/widget","_rev":"3-abc","maintainers":[{"name":"alice","email":"alice@example.com"}]}`,
			opOwner, false,
		},
		{
			"owner on the package path",
			pkg,
			`{"_id":"@acme/widget","_rev":"3-abc","maintainers":[{"name":"alice"}]}`,
			opOwner, false,
		},
		{
			"owner body with versions null is still an owner change",
			rev,
			`{"_id":"@acme/widget","_rev":"3-abc","versions":null,"maintainers":[{"name":"alice"}]}`,
			opOwner, false,
		},
		{
			"unpublish a version: the packument minus the version",
			rev,
			`{"_id":"@acme/widget","name":"@acme/widget","_rev":"3-abc","dist-tags":{"latest":"1.0.0"},"versions":{"1.0.0":{"name":"@acme/widget","version":"1.0.0"}}}`,
			opUnpublishVersion, false,
		},
		{
			"an empty versions object is an unpublish, not an owner change",
			rev,
			`{"_id":"@acme/widget","_rev":"3-abc","versions":{},"maintainers":[{"name":"alice"}]}`,
			opUnpublishVersion, false,
		},
		{"empty object on the package path", pkg, `{}`, "", true},
		{"empty object on a -rev path", rev, `{}`, "", true},
		{"only a name", rev, `{"name":"@acme/widget"}`, "", true},
		{"an attachment on a -rev path", rev, `{"versions":{"1.0.0":{}},"_attachments":{"a.tgz":{"data":"AA=="}}}`, "", true},
		{"users null and nothing else", pkg, `{"users":null}`, "", true},
	}
	for _, tc := range tests {
		t.Run(tc.name, func(t *testing.T) {
			var doc putDocument
			if err := json.Unmarshal([]byte(tc.body), &doc); err != nil {
				t.Fatalf("bad fixture: %v", err)
			}
			got, err := classifyPut(tc.route, doc)
			if (err != nil) != tc.wantErr || got != tc.want {
				t.Fatalf("classifyPut = %q, %v; want %q (error %v)", got, err, tc.want, tc.wantErr)
			}
		})
	}
}

func TestWriteOpPermissions(t *testing.T) {
	for op, want := range map[writeOp]rbac.Permission{
		opPublish:          rbac.PermissionNPMPublish,
		opDeprecate:        rbac.PermissionNPMPublish,
		opDistTagAdd:       rbac.PermissionNPMPublish,
		opDistTagRemove:    rbac.PermissionNPMPublish,
		opUnpublishVersion: rbac.PermissionNPMUnpublish,
		opUnpublishPackage: rbac.PermissionNPMUnpublish,
		opUnpublishTarball: rbac.PermissionNPMUnpublish,
		opOwner:            rbac.PermissionNPMPublish,
		opStar:             rbac.PermissionNPMPublish,
		opAccess:           rbac.PermissionNPMPublish,
		opStage:            rbac.PermissionNPMPublish,
	} {
		if got := op.permission(); got != want {
			t.Errorf("%s needs %s, want %s", op, got, want)
		}
	}
	for _, op := range []writeOp{opOwner, opStar, opAccess, opStage} {
		if op.unsupportedMessage() == "" {
			t.Errorf("%s has no 501 message", op)
		}
	}
	for _, op := range []writeOp{opPublish, opDeprecate, opDistTagAdd, opDistTagRemove, opUnpublishVersion, opUnpublishPackage, opUnpublishTarball} {
		if op.unsupportedMessage() != "" {
			t.Errorf("%s is supported but has a 501 message", op)
		}
	}
}
