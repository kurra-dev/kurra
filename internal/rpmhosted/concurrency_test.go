package rpmhosted_test

import (
	"bytes"
	"context"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"sync"
	"testing"
)

// Of N racing uploads of one package with different bytes, exactly one wins,
// the rest get 409, and the served .rpm is the winner's and matches the
// checksum primary.xml advertises.
func TestConcurrentSamePackage_KeepsWinnersRPM(t *testing.T) {
	e := newEnv(t)
	const n = 8

	rpms := make([][]byte, n)
	reqs := make([]*http.Request, n)
	for i := range n {
		rpms[i] = append(testRPM(t), fmt.Sprintf("bytes from uploader %d", i)...)
		reqs[i] = uploadRequest(t, tokenMember, e.uploadPath(e.tenant, e.hosted.ID), rpms[i])
	}
	codes := raceRequests(e, reqs)

	created := 0
	for i, code := range codes {
		switch code {
		case http.StatusCreated:
			created++
		case http.StatusConflict:
		default:
			t.Fatalf("uploader %d: status = %d, want 201 or 409", i, code)
		}
	}
	if created != 1 {
		t.Fatalf("created = %d of %d, want exactly 1 (codes %v)", created, n, codes)
	}

	rec := e.getMember("/rpm/corp/Packages/kurra-test-1.0.0-1.noarch.rpm")
	requireStatus(t, rec, http.StatusOK)
	winner := -1
	for i, b := range rpms {
		if bytes.Equal(rec.Body.Bytes(), b) {
			winner = i
		}
	}
	if winner < 0 || codes[winner] != http.StatusCreated {
		t.Fatalf("served .rpm is uploader %d's (codes %v), want the 201 winner's", winner, codes)
	}
	repomd := e.getMember("/rpm/corp/repodata/repomd.xml").Body.String()
	primary := gunzip(t, e.getMember("/rpm/corp/repodata/"+metadataName(t, repomd, "primary")).Body.Bytes())
	if !bytes.Contains(primary, []byte(sha256Hex(rec.Body.Bytes()))) {
		t.Fatalf("primary.xml does not advertise the served .rpm's sha256: %s", primary)
	}
}

// Packages published at the same time all end up in the metadata, with and
// without tenant signing: the snapshot generator never leaves a published
// package out of the newest snapshot.
func TestConcurrentDistinctPackages_AllAppearInTheNewestSnapshot(t *testing.T) {
	packages := []struct {
		name string
		file func(t *testing.T) []byte
	}{
		{"kurra-test", testRPM},
		{"vfy-big", func(t *testing.T) []byte { return headerFixture(t, "unsigned-v4.vfy-big-1.0-1.noarch.hdr.rpm") }},
		{"vfy-sup", func(t *testing.T) []byte { return headerFixture(t, "unsigned-v4.vfy-sup-1.0-1.noarch.rpm") }},
		{"vfy-rich", func(t *testing.T) []byte { return headerFixture(t, "unsigned-v6.vfy-rich-2.5_git1-7.fc44.noarch.rpm") }},
	}
	for _, mode := range []string{"none", "tenant"} {
		t.Run(mode, func(t *testing.T) {
			e := newEnv(t)
			reg, slug := e.hosted, "corp"
			if mode == "tenant" {
				reg, slug = e.signed, "signed"
			}

			var reqs []*http.Request
			var want []string
			for _, p := range packages {
				reqs = append(reqs, uploadRequest(t, tokenMember, e.uploadPath(e.tenant, reg.ID), p.file(t)))
				want = append(want, p.name)
			}
			for i, code := range raceRequests(e, reqs) {
				if code != http.StatusCreated {
					t.Fatalf("upload of %s: status = %d, want 201", want[i], code)
				}
			}

			var repomd []byte
			if mode == "tenant" {
				s := newSigner(t)
				e.registerKeys(t, reg, s.public(t))
				_, pending := e.pending(t, reg)
				requireStatus(t, e.putSignature(reg, "", s.sign(t, pending)), http.StatusOK)
				repomd = pending
			} else {
				repomd = e.getMember("/rpm/" + slug + "/repodata/repomd.xml").Body.Bytes()
			}
			primary := string(gunzip(t, e.getMember("/rpm/"+slug+"/repodata/"+metadataName(t, string(repomd), "primary")).Body.Bytes()))
			for _, name := range want {
				if !strings.Contains(primary, "<name>"+name+"</name>") {
					t.Errorf("newest snapshot lacks %s", name)
				}
			}
			if !strings.Contains(primary, fmt.Sprintf(`packages="%d"`, len(packages))) {
				t.Errorf("primary.xml does not count %d packages: %.200s", len(packages), primary)
			}
		})
	}
}

// raceRequests sends the requests at once and returns the status codes.
func raceRequests(e *env, reqs []*http.Request) []int {
	codes := make([]int, len(reqs))
	var wg sync.WaitGroup
	start := make(chan struct{})
	for i := range reqs {
		wg.Add(1)
		go func() {
			defer wg.Done()
			<-start
			rec := httptest.NewRecorder()
			e.router.ServeHTTP(rec, reqs[i])
			codes[i] = rec.Code
		}()
	}
	close(start)
	wg.Wait()
	return codes
}

// A tenant's rows are deleted with its purged registry and nothing else is.
func TestPurgeHookDeletesOnlyTheRegistrysRows(t *testing.T) {
	e := newEnv(t)
	e.mustUpload(t, e.hosted, testRPM(t))
	e.mustUpload(t, e.signed, testRPM(t))
	if rec := serve(e.router, uploadRequest(t, tokenOther, e.uploadPath(e.otherTenant, e.otherHosted.ID), testRPM(t))); rec.Code != http.StatusCreated {
		t.Fatalf("other tenant upload: %d", rec.Code)
	}
	ctx := context.Background()

	n, err := e.store.DeleteRegistryRows(ctx, e.tenant, e.hosted.ID)
	if err != nil || n == 0 {
		t.Fatalf("DeleteRegistryRows = %d, %v", n, err)
	}
	if n, err := e.store.DeleteRegistryRows(ctx, e.tenant, e.hosted.ID); err != nil || n != 0 {
		t.Fatalf("second DeleteRegistryRows = %d, %v, want an idempotent 0", n, err)
	}
	for _, c := range []struct {
		tenant, registry string
		want             int
	}{{e.tenant, e.hosted.ID, 0}, {e.tenant, e.signed.ID, 1}, {e.otherTenant, e.otherHosted.ID, 1}} {
		pkgs, err := e.store.ListReady(ctx, c.tenant, c.registry)
		if err != nil || len(pkgs) != c.want {
			t.Errorf("registry %s: %d packages, err %v, want %d", c.registry, len(pkgs), err, c.want)
		}
	}
	// A registry id of another tenant finds nothing.
	if pkgs, err := e.store.ListReady(ctx, e.otherTenant, e.signed.ID); err != nil || len(pkgs) != 0 {
		t.Errorf("another tenant lists %d packages of this tenant's registry (err %v)", len(pkgs), err)
	}
}
