package composerhosted_test

import (
	"net/http"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/composerpackage"
)

const updateCmd = "composer update --no-interaction --no-progress --no-scripts --no-plugins 2>&1"
const installCmd = "composer install --no-interaction --no-progress --no-scripts --no-plugins 2>&1"

// publicLookalike is a repository that has acme/widgets 9.9.9: what a lower
// repository, such as a public registry, would hand Composer if the hosted
// registry let the name fall through.
func publicLookalike() map[string]any {
	return map[string]any{"type": "package", "package": map[string]any{
		"name": "acme/widgets", "version": "9.9.9",
		"dist": map[string]any{"type": "zip", "url": "http://127.0.0.1:9/never-fetched.zip"},
	}}
}

// A package whose versions were all removed is an empty list in the hosted
// registry, and a real Composer stops there: the same name in a repository
// listed after it is not used. A name the registry never had is a 404 and is
// still looked up in the next repository.
func TestRealComposer_AllRemovedDoesNotFallThrough(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		client, router := newComposerClient(t, e)
		repos := []any{client.hostedRepo(hostedSlug), publicLookalike(), map[string]any{"packagist.org": false}}
		resolve := func(name string) composerRun {
			return client.runProject(project{
				repositories: repos, require: map[string]string{name: "*"}, auth: client.basicAuth("kurra_test"),
				script: "composer update --no-interaction --no-progress --no-install --no-scripts --no-plugins 2>&1",
			})
		}

		// Control: the hosted registry has no such package, so the next repository answers.
		res := resolve("acme/widgets")
		if res.err != nil || res.lockedPackage("acme/widgets")["version"] != "9.9.9" {
			t.Fatalf("a name the registry never had: err = %v, output:\n%s; want it resolved from the next repository", res.err, res.output)
		}

		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		res = resolve("acme/widgets")
		if res.err != nil || res.lockedPackage("acme/widgets")["version"] != "1.0.0" {
			t.Fatalf("hosted package: err = %v, output:\n%s; want 1.0.0 from the hosted registry", res.err, res.output)
		}

		e.removeVersion("acme/widgets", "1.0.0")
		res = resolve("acme/widgets")
		if res.err == nil || res.lockedPackage("acme/widgets") != nil || strings.Contains(res.output, "9.9.9") {
			t.Fatalf("all versions removed: err = %v, output:\n%s; want a failure and no fall-through to 9.9.9", res.err, res.output)
		}
		t.Logf("all-removed output:\n%s", res.output)
	})
}

// A moving branch: Composer sees the dist reference change on update, and a
// lock that pins the earlier upload keeps installing from a cold cache while
// the upload is inside its retention window.
func TestRealComposer_DevBranchMovesAndOldLockStillInstalls(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		client, router := newComposerClient(t, e)
		run := func(lock, script string) composerRun {
			return client.runProject(project{
				repositories: []any{client.hostedRepo(hostedSlug), map[string]any{"packagist.org": false}},
				require:      map[string]string{"acme/widgets": "dev-main"}, stability: "dev",
				auth: client.basicAuth("kurra_test"), lock: lock, script: script,
			})
		}
		zipFor := func(marker string) []byte {
			return buildZip(t, zipSpec{
				name: "acme/widgets", payload: marker,
				extra: map[string]any{"autoload": map[string]any{"psr-4": map[string]any{"Acme\\Widgets\\": "src/"}}},
				files: map[string]string{"src/Widget.php": "<?php namespace Acme\\Widgets; class Widget { const V = '" + marker + "'; }\n"},
			})
		}
		first, second := zipFor("first"), zipFor("second")
		firstRef := composerpackage.Reference(sha256Hex(first))
		secondRef := composerpackage.Reference(sha256Hex(second))

		e.mustUpload(t, router, "dev-main", first)
		res := run("", installCmd)
		if res.err != nil {
			t.Fatalf("install of dev-main: %v\n%s", res.err, res.output)
		}
		locked := res.lockedPackage("acme/widgets")
		if locked == nil || locked["dist"].(map[string]any)["reference"] != firstRef {
			t.Fatalf("locked = %v, want dist reference %s", locked, firstRef)
		}
		lock1 := res.lockText

		// The branch moves.
		e.mustUpload(t, router, "dev-main", second)

		// The old lock still installs the earlier upload (cold cache in a fresh container).
		res = run(lock1, installCmd+"; grep -r \"V = \" vendor/acme 2>/dev/null")
		if res.err != nil || !strings.Contains(res.output, "V = 'first'") {
			t.Fatalf("install from the old lock: err = %v, output:\n%s; want the first upload", res.err, res.output)
		}

		// An update sees the branch moved and locks the new reference.
		res = run(lock1, "composer update acme/widgets --no-interaction --no-progress --no-scripts --no-plugins 2>&1; grep -r \"V = \" vendor/acme 2>/dev/null")
		if res.err != nil {
			t.Fatalf("update after the move: %v\n%s", res.err, res.output)
		}
		locked = res.lockedPackage("acme/widgets")
		if locked == nil || locked["dist"].(map[string]any)["reference"] != secondRef || !strings.Contains(res.output, "V = 'second'") {
			t.Fatalf("after the update: locked = %v, output:\n%s; want the reference %s and the second upload", locked, res.output, secondRef)
		}

		// Past the retention window the old lock no longer installs.
		e.ageSuperseded("acme/widgets", "dev-main", timeAgoDays(31))
		res = run(lock1, installCmd)
		if res.err == nil || !strings.Contains(res.output, "404") {
			t.Fatalf("install from the old lock after the window: err = %v, output:\n%s; want a 404 failure", res.err, res.output)
		}
		requests := client.requests(".zip")
		if len(requests) == 0 {
			t.Fatal("no zip was requested")
		}
	})
}

// Composer warns about an abandoned package, naming its replacement, and
// clearing the flag removes the warning; the package installs either way.
func TestRealComposer_AbandonedFlag(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		client, router := newComposerClient(t, e)
		install := func() composerRun {
			return client.runProject(project{
				repositories: []any{client.hostedRepo(hostedSlug), map[string]any{"packagist.org": false}},
				require:      map[string]string{"acme/widgets": "^1.0"}, auth: client.basicAuth("kurra_test"), script: installCmd,
			})
		}
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))

		if res := install(); res.err != nil || strings.Contains(res.output, "abandoned") {
			t.Fatalf("an ordinary package: err = %v, output:\n%s", res.err, res.output)
		}

		abandon := e.abandonPath(e.hosted, "acme/widgets")
		requireStatus(t, e.adminDo(router, http.MethodPut, abandon, "kurra_test", `{"replacement":"acme/gadgets"}`), http.StatusOK)
		res := install()
		if res.err != nil || !strings.Contains(res.output, "Package acme/widgets is abandoned") || !strings.Contains(res.output, "Use acme/gadgets instead") {
			t.Fatalf("an abandoned package: err = %v, output:\n%s; want Composer's abandoned warning naming the replacement", res.err, res.output)
		}
		if res.lockedPackage("acme/widgets")["abandoned"] != "acme/gadgets" {
			t.Fatalf("the lock does not record the flag: %v", res.lockedPackage("acme/widgets"))
		}

		requireStatus(t, e.adminDo(router, http.MethodPut, abandon, "kurra_test", ""), http.StatusOK)
		if res := install(); res.err != nil || !strings.Contains(res.output, "Package acme/widgets is abandoned") || strings.Contains(res.output, "Use ") {
			t.Fatalf("abandoned without a replacement: err = %v, output:\n%s", res.err, res.output)
		}

		requireStatus(t, e.adminDo(router, http.MethodDelete, abandon, "kurra_test", ""), http.StatusOK)
		if res := install(); res.err != nil || strings.Contains(res.output, "abandoned") {
			t.Fatalf("after clearing the flag: err = %v, output:\n%s", res.err, res.output)
		}
	})
}

// Composer's own cache revalidates documents it already holds: a second update
// in one project asks again and gets 304s, not new copies; and both credential
// styles Composer has (http-basic and bearer) are accepted, a wrong bearer is
// a 401.
func TestRealComposer_RevalidationAndCredentialStyles(t *testing.T) {
	eachStore(t, func(t *testing.T, e *env) {
		client, router := newComposerClient(t, e)
		e.mustUpload(t, router, "1.0.0", pkgZip(t, "acme/widgets"))
		repos := []any{client.hostedRepo(hostedSlug), map[string]any{"packagist.org": false}}

		res := client.runProject(project{
			repositories: repos, require: map[string]string{"acme/widgets": "^1.0"}, auth: client.basicAuth("kurra_test"),
			script: updateCmd + "; " + updateCmd + "; " + updateCmd,
		})
		if res.err != nil {
			t.Fatalf("repeated updates: %v\n%s", res.err, res.output)
		}
		var notModified int
		for _, r := range client.requests("/p2/acme/widgets.json") {
			t.Logf("p2 request: %s status %d If-Modified-Since=%q If-None-Match=%q", r.method, r.status, r.ifModified, r.ifNoneMatch)
			if r.status == http.StatusNotModified {
				notModified++
			}
		}
		for _, r := range client.requests("/packages.json") {
			t.Logf("packages.json request: %s status %d If-Modified-Since=%q If-None-Match=%q", r.method, r.status, r.ifModified, r.ifNoneMatch)
		}
		if notModified == 0 {
			t.Fatalf("no p2 request was answered 304; Composer's revalidation did not reach the validators")
		}
		for _, r := range client.requests("") {
			if r.method == http.MethodHead {
				t.Fatalf("Composer sent a HEAD: %+v", r)
			}
		}

		res = client.runProject(project{
			repositories: repos, require: map[string]string{"acme/widgets": "^1.0"}, auth: client.bearerAuth("kurra_test"), script: installCmd,
		})
		if res.err != nil || res.lockedPackage("acme/widgets") == nil {
			t.Fatalf("a bearer token: err = %v, output:\n%s", res.err, res.output)
		}
		res = client.runProject(project{
			repositories: repos, require: map[string]string{"acme/widgets": "^1.0"}, auth: client.bearerAuth("wrong"), script: installCmd,
		})
		if res.err == nil || !strings.Contains(res.output, "401") {
			t.Fatalf("a wrong bearer token: err = %v, output:\n%s; want a 401 failure", res.err, res.output)
		}
		t.Logf("wrong bearer output:\n%s", res.output)
		// With no credentials at all Composer cannot proceed; the challenge it
		// receives is the one a client waiting for it needs.
		res = client.runProject(project{
			repositories: repos, require: map[string]string{"acme/widgets": "^1.0"}, auth: map[string]any{}, script: installCmd,
		})
		if res.err == nil || !strings.Contains(res.output, "401") {
			t.Fatalf("no credentials: err = %v, output:\n%s; want a 401 failure", res.err, res.output)
		}
		t.Logf("no credentials output:\n%s", res.output)
	})
}
