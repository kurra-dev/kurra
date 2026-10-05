package apkfile_test

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"crypto/rand"
	"crypto/rsa"
	"crypto/sha1" //nolint:gosec // matches the index checksum
	"encoding/base64"
	"errors"
	"reflect"
	"strings"
	"testing"

	"github.com/kurra-dev/kurra/internal/apkfile"
	"github.com/kurra-dev/kurra/internal/apkfile/apkfiletest"
)

func testKey(t *testing.T) *rsa.PrivateKey {
	t.Helper()
	k, err := rsa.GenerateKey(rand.Reader, 2048)
	if err != nil {
		t.Fatal(err)
	}
	return k
}

func TestParse_Unsigned(t *testing.T) {
	b := apkfiletest.Build(apkfiletest.Options{
		Name: "py3-foo-bar", Version: "2.0_rc1-r3", Arch: "aarch64", Desc: "A thing",
		ExtraPkgInfo: []string{"depend = so:libc.musl-x86_64.so.1", "depend = python3", "provides = foo=2.0", "install_if = docs foo=2.0", "replaces = old", "provider_priority = 10"},
		Files:        map[string]string{"usr/bin/foo": "x"},
		ControlFiles: map[string]string{".post-install": "#!/bin/sh\n"},
	})
	p, err := apkfile.Parse(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	i := p.Info
	if i.Name != "py3-foo-bar" || i.Version != "2.0_rc1-r3" || i.Arch != "aarch64" || i.Description != "A thing" || i.Origin != "py3-foo-bar" {
		t.Fatalf("info = %+v", i)
	}
	if !reflect.DeepEqual(i.Depends, []string{"so:libc.musl-x86_64.so.1", "python3"}) || !reflect.DeepEqual(i.Provides, []string{"foo=2.0"}) ||
		!reflect.DeepEqual(i.InstallIf, []string{"docs foo=2.0"}) || i.ProviderPriority != 10 || i.Size != 1 || i.BuildDate != 1700000000 || i.DataHash == "" {
		t.Fatalf("info = %+v", i)
	}
	if p.Signature != nil {
		t.Fatal("unexpected signature")
	}
	sum := sha1.Sum(p.ControlRaw) //nolint:gosec
	if want := "Q1" + base64.StdEncoding.EncodeToString(sum[:]); p.IndexChecksum() != want {
		t.Fatalf("checksum = %s, want %s", p.IndexChecksum(), want)
	}
	// The data segment starts exactly where the control segment ends.
	seg := apkfiletest.BuildSegments(apkfiletest.Options{
		Name: "py3-foo-bar", Version: "2.0_rc1-r3", Arch: "aarch64", Desc: "A thing",
		ExtraPkgInfo: []string{"depend = so:libc.musl-x86_64.so.1", "depend = python3", "provides = foo=2.0", "install_if = docs foo=2.0", "replaces = old", "provider_priority = 10"},
		Files:        map[string]string{"usr/bin/foo": "x"},
		ControlFiles: map[string]string{".post-install": "#!/bin/sh\n"},
	})
	if !bytes.Equal(b[p.ControlEnd:], seg.Data) || !bytes.Equal(p.ControlRaw, seg.Control) {
		t.Fatal("segment boundaries are off")
	}
	e := p.IndexEntry(int64(len(b)))
	if !reflect.DeepEqual(e.InstallIf, []string{"docs", "foo=2.0"}) || e.Size != int64(len(b)) || e.Checksum != p.IndexChecksum() {
		t.Fatalf("entry = %+v", e)
	}
}

func TestParse_Signed(t *testing.T) {
	key := testKey(t)
	for _, algo := range []apkfile.HashAlgo{apkfile.AlgoSHA1, apkfile.AlgoSHA256} {
		t.Run(string(algo), func(t *testing.T) {
			b := apkfiletest.Build(apkfiletest.Options{SignKey: key, KeyName: "me@example.test-1.rsa.pub", Algo: algo, Files: map[string]string{"a": "b"}})
			p, err := apkfile.Parse(bytes.NewReader(b))
			if err != nil {
				t.Fatal(err)
			}
			if p.Signature == nil || p.Signature.KeyName != "me@example.test-1.rsa.pub" || p.Signature.Algo != algo {
				t.Fatalf("signature = %+v", p.Signature)
			}
			if err := apkfiletest.Verify(&key.PublicKey, p.Signature, p.SignedBytes()); err != nil {
				t.Fatalf("verify: %v", err)
			}
			if err := apkfiletest.Verify(&key.PublicKey, p.Signature, append([]byte{0}, p.SignedBytes()...)); err == nil {
				t.Fatal("verified tampered bytes")
			}
		})
	}
}

func TestParse_Rejects(t *testing.T) {
	good := apkfiletest.Build(apkfiletest.Options{})
	bad := func(info ...string) []byte {
		return apkfiletest.Build(apkfiletest.Options{OmitPkgInfo: true, ControlFiles: map[string]string{".PKGINFO": strings.Join(info, "\n")}})
	}
	tests := map[string][]byte{
		"empty":            nil,
		"garbage":          []byte("not a package at all"),
		"truncated header": good[:5],
		"truncated body":   good[:len(good)/4],
		"no pkginfo":       apkfiletest.Build(apkfiletest.Options{OmitPkgInfo: true}),
		"no name":          bad("pkgver = 1.0-r0", "arch = x86_64"),
		"bad name":         bad("pkgname = ../evil", "pkgver = 1.0-r0", "arch = x86_64"),
		"uppercase name":   bad("pkgname = Evil", "pkgver = 1.0-r0", "arch = x86_64"),
		"bad version":      bad("pkgname = a", "pkgver = banana", "arch = x86_64"),
		"bad arch":         bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86/64"),
		"duplicate field":  bad("pkgname = a", "pkgname = b", "pkgver = 1.0-r0", "arch = x86_64"),
		"bad size":         bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "size = -3"),
		"bad datahash":     bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "datahash = zz"),
		"no equals":        bad("pkgname = a", "pkgver", "arch = x86_64"),
		"depend space":     bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "depend = b c"),
		"depend mid CR":    bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "depend = b\rP:evil"),
		"depend empty":     bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "depend ="),
		"provides space":   bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "provides = b\tc"),
		"pkgdesc mid CR":   bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "pkgdesc = x\ry"),
		"oversize pkginfo": bad("pkgname = a", "pkgver = 1.0-r0", "arch = x86_64", "pkgdesc = "+strings.Repeat("x", apkfile.MaxPkgInfoBytes)),
		"signature only":   apkfiletest.BuildSegments(apkfiletest.Options{SignKey: testKey(t)}).Signature,
	}
	for name, b := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := apkfile.Parse(bytes.NewReader(b)); !errors.Is(err, apkfile.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestParse_UnsupportedSignatureType(t *testing.T) {
	seg := apkfiletest.BuildSegments(apkfiletest.Options{})
	sig := gz(t, ".SIGN.DSA.k.pub", "xxxx")
	if _, err := apkfile.Parse(bytes.NewReader(append(sig, seg.Control...))); !errors.Is(err, apkfile.ErrInvalid) {
		t.Fatalf("err = %v", err)
	}
}

// gz builds a gzip tar holding one file.
func gz(t *testing.T, name, body string) []byte {
	t.Helper()
	seg := apkfiletest.BuildSegments(apkfiletest.Options{OmitPkgInfo: true, ControlFiles: map[string]string{name: body}})
	return seg.Control
}

func TestParse_DecompressionBomb(t *testing.T) {
	// A control segment whose tar inflates far past the cap.
	big := strings.Repeat("a", 1<<20)
	files := map[string]string{}
	for i := 0; i < 40; i++ {
		files[".x"+string(rune('a'+i%26))+string(rune('a'+i/26))] = big
	}
	// Unwanted entries are skipped, but still count against the tar cap.
	seg := apkfiletest.BuildSegments(apkfiletest.Options{ControlFiles: files})
	if _, err := apkfile.Parse(bytes.NewReader(seg.Control)); !errors.Is(err, apkfile.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
	// An oversize compressed segment is refused too.
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.NoCompression)
	_, _ = zw.Write(make([]byte, 5<<20))
	_ = zw.Close()
	if _, err := apkfile.Parse(&buf); !errors.Is(err, apkfile.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}

func TestParse_MultiSegmentBoundaries(t *testing.T) {
	// The reader must not run into the data segment: trailing garbage after
	// the control segment is left unread.
	seg := apkfiletest.BuildSegments(apkfiletest.Options{})
	b := append(append([]byte(nil), seg.Control...), []byte("trailing garbage that is not gzip")...)
	p, err := apkfile.Parse(bytes.NewReader(b))
	if err != nil {
		t.Fatal(err)
	}
	if !bytes.Equal(p.ControlRaw, seg.Control) || p.ControlEnd != int64(len(seg.Control)) {
		t.Fatalf("control end = %d, want %d", p.ControlEnd, len(seg.Control))
	}
}

func sampleEntries() []apkfile.IndexEntry {
	return []apkfile.IndexEntry{
		{Checksum: "Q1zzz", Name: "zlib", Version: "1.3-r0", Arch: "x86_64", Size: 100, InstalledSize: 300, Description: "compression", URL: "https://zlib.net", License: "Zlib", Origin: "zlib", Maintainer: "A <a@b.c>", BuildTime: 1700000000, Commit: "abc", Depends: []string{"so:libc.musl-x86_64.so.1"}, Provides: []string{"so:libz.so.1=1.3"}, InstallIf: []string{"docs", "zlib=1.3"}, ProviderPriority: 5},
		{Checksum: "Q1bbb", Name: "busybox", Version: "1.36.1-r10", Arch: "x86_64", Size: 5, InstalledSize: 6},
		{Checksum: "Q1aaa", Name: "busybox", Version: "1.36.1-r9", Arch: "x86_64", Size: 5, InstalledSize: 6},
		{Checksum: "Q1ccc", Name: "busybox", Version: "1.36.1-r9", Arch: "aarch64", Size: 5, InstalledSize: 6},
	}
}

func TestIndex_RoundTripAndOrder(t *testing.T) {
	content, err := apkfile.WriteIndex(sampleEntries(), "Alpine v3.19")
	if err != nil {
		t.Fatal(err)
	}
	x, err := apkfile.ParseIndex(bytes.NewReader(content))
	if err != nil {
		t.Fatal(err)
	}
	if x.Signature != nil || x.Description != "Alpine v3.19" || !bytes.Equal(x.ContentRaw, content) {
		t.Fatalf("index = %+v", x)
	}
	var order []string
	for _, e := range x.Entries {
		order = append(order, e.Name+"-"+e.Version+"."+e.Arch)
	}
	want := []string{"busybox-1.36.1-r9.aarch64", "busybox-1.36.1-r9.x86_64", "busybox-1.36.1-r10.x86_64", "zlib-1.3-r0.x86_64"}
	if !reflect.DeepEqual(order, want) {
		t.Fatalf("order = %v", order)
	}
	last := x.Entries[3]
	if !reflect.DeepEqual(last, sampleEntries()[0]) {
		t.Fatalf("round trip = %+v", last)
	}
}

func TestIndex_Deterministic(t *testing.T) {
	a, _ := apkfile.WriteIndex(sampleEntries(), "d")
	rev := sampleEntries()
	for i, j := 0, len(rev)-1; i < j; i, j = i+1, j-1 {
		rev[i], rev[j] = rev[j], rev[i]
	}
	b, _ := apkfile.WriteIndex(rev, "d")
	if !bytes.Equal(a, b) {
		t.Fatal("output depends on input order")
	}
	// No gzip name or mtime.
	zr, err := gzip.NewReader(bytes.NewReader(a))
	if err != nil {
		t.Fatal(err)
	}
	if zr.Name != "" || !zr.ModTime.IsZero() && zr.ModTime.Unix() != 0 {
		t.Fatalf("gzip header = %q %v", zr.Name, zr.ModTime)
	}
	s1, _ := apkfile.BuildSignatureSegment("k.rsa.pub", apkfile.AlgoSHA256, []byte("sig"))
	s2, _ := apkfile.BuildSignatureSegment("k.rsa.pub", apkfile.AlgoSHA256, []byte("sig"))
	if !bytes.Equal(s1, s2) {
		t.Fatal("signature segment is not deterministic")
	}
}

func TestIndex_Signed(t *testing.T) {
	key := testKey(t)
	for _, algo := range []apkfile.HashAlgo{apkfile.AlgoSHA1, apkfile.AlgoSHA256} {
		b := apkfiletest.BuildIndex(sampleEntries(), "desc", key, "repo.rsa.pub", algo)
		x, err := apkfile.ParseIndex(bytes.NewReader(b))
		if err != nil {
			t.Fatal(err)
		}
		if x.Signature == nil || x.Signature.KeyName != "repo.rsa.pub" || x.Signature.Algo != algo {
			t.Fatalf("signature = %+v", x.Signature)
		}
		if err := apkfiletest.Verify(&key.PublicKey, x.Signature, x.SignedBytes()); err != nil {
			t.Fatalf("verify: %v", err)
		}
		if len(x.Entries) != 4 {
			t.Fatalf("entries = %d", len(x.Entries))
		}
	}
}

func TestBuildSignatureSegment_Rejects(t *testing.T) {
	for _, c := range []struct {
		key  string
		algo apkfile.HashAlgo
		sig  []byte
	}{
		{"", apkfile.AlgoSHA256, []byte("s")},
		{"a/b", apkfile.AlgoSHA256, []byte("s")},
		{"k", "md5", []byte("s")},
		{"k", apkfile.AlgoSHA1, nil},
	} {
		if _, err := apkfile.BuildSignatureSegment(c.key, c.algo, c.sig); !errors.Is(err, apkfile.ErrInvalid) {
			t.Errorf("%+v: err = %v", c, err)
		}
	}
}

func TestWriteIndex_Rejects(t *testing.T) {
	for name, e := range map[string]apkfile.IndexEntry{
		"no checksum": {Name: "a", Version: "1-r0"},
		"bad name":    {Checksum: "Q1x", Name: "A b", Version: "1-r0"},
		"bad version": {Checksum: "Q1x", Name: "a", Version: "x"},
		"newline":     {Checksum: "Q1x", Name: "a", Version: "1-r0", Description: "a\nP:evil"},
		"dep space":   {Checksum: "Q1x", Name: "a", Version: "1-r0", Depends: []string{"a b"}},
	} {
		if _, err := apkfile.WriteIndex([]apkfile.IndexEntry{e}, ""); !errors.Is(err, apkfile.ErrInvalid) {
			t.Errorf("%s: err = %v", name, err)
		}
	}
}

func TestParseIndex_Rejects(t *testing.T) {
	good, _ := apkfile.WriteIndex(sampleEntries(), "d")
	signed := apkfiletest.BuildIndex(sampleEntries(), "d", testKey(t), "k", "")
	tests := map[string][]byte{
		"empty":       nil,
		"garbage":     []byte("garbage"),
		"truncated":   good[:len(good)/2],
		"extra":       append(append([]byte(nil), good...), good...),
		"no APKINDEX": apkfiletest.Build(apkfiletest.Options{}),
		"bad line":    gz(t, "APKINDEX", "no colon here\n"),
		"bad number":  gz(t, "APKINDEX", "C:Q1x\nP:a\nV:1-r0\nS:abc\n\n"),
		"bad entry":   gz(t, "APKINDEX", "C:Q1x\nP:BAD\nV:1-r0\n\n"),
		"sig only":    signed[:bytes.Index(signed, good[:10])],
	}
	for name, b := range tests {
		t.Run(name, func(t *testing.T) {
			if _, err := apkfile.ParseIndex(bytes.NewReader(b)); !errors.Is(err, apkfile.ErrInvalid) {
				t.Fatalf("err = %v, want ErrInvalid", err)
			}
		})
	}
}

func TestParseIndex_Bomb(t *testing.T) {
	// A tiny archive that inflates past the cap must be refused.
	var buf bytes.Buffer
	zw, _ := gzip.NewWriterLevel(&buf, gzip.BestCompression)
	tw := tar.NewWriter(zw)
	const size = 400 << 20
	if err := tw.WriteHeader(&tar.Header{Name: "junk", Mode: 0o644, Size: size, Typeflag: tar.TypeReg}); err != nil {
		t.Fatal(err)
	}
	chunk := make([]byte, 1<<20)
	for i := 0; i < size/len(chunk); i++ {
		if _, err := tw.Write(chunk); err != nil {
			t.Fatal(err)
		}
	}
	_ = tw.Close()
	_ = zw.Close()
	if buf.Len() > 4<<20 {
		t.Fatalf("test archive is %d bytes", buf.Len())
	}
	if _, err := apkfile.ParseIndex(&buf); !errors.Is(err, apkfile.ErrInvalid) {
		t.Fatalf("err = %v, want ErrInvalid", err)
	}
}
