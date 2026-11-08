package ocibuild

import (
	"strings"
	"testing"
	"unicode/utf8"
)

const validDigest = "sha256:7378260c0a098d27ac206225db5e7d92b8c7c84ea7afccc86eeb513756bbd392"

func TestAnnotationsFrom(t *testing.T) {
	got := AnnotationsFrom(map[string]string{
		AnnotationBaseName:                 " debian:trixie-slim\x00 ",
		AnnotationBaseDigest:               validDigest,
		AnnotationSource:                   "https://github.com/nginx/docker-nginx.git" + string(rune(0x202e)),
		AnnotationRevision:                 "6fabb4c9\n",
		"org.opencontainers.image.version": "1.31.8",
	})
	want := Annotations{BaseName: "debian:trixie-slim", BaseDigest: validDigest, Source: "https://github.com/nginx/docker-nginx.git", Revision: "6fabb4c9"}
	if got != want {
		t.Fatalf("AnnotationsFrom = %+v, want %+v", got, want)
	}
	if !AnnotationsFrom(nil).IsZero() {
		t.Fatal("AnnotationsFrom(nil) is not zero")
	}
}

func TestAnnotationsFrom_DropsMalformedBaseDigest(t *testing.T) {
	for _, d := range []string{"sha256:../../etc/passwd", "md5:abc", "sha256:ABC"} {
		if got := AnnotationsFrom(map[string]string{AnnotationBaseDigest: d}); got.BaseDigest != "" {
			t.Errorf("base digest %q kept as %q", d, got.BaseDigest)
		}
	}
}

func TestAnnotationsFrom_CapsOnARuneBoundary(t *testing.T) {
	long := strings.Repeat("é", maxSourceBytes)
	got := AnnotationsFrom(map[string]string{AnnotationSource: long, AnnotationBaseName: "\xff\xfe"})
	if len(got.Source) > maxSourceBytes || !utf8.ValidString(got.Source) {
		t.Fatalf("source is %d bytes, valid UTF-8 %v", len(got.Source), utf8.ValidString(got.Source))
	}
	if !utf8.ValidString(got.BaseName) {
		t.Fatalf("base name %q is not valid UTF-8", got.BaseName)
	}
}

func TestOverlay(t *testing.T) {
	index := Annotations{BaseName: "debian", Source: "https://example.test/index", Revision: "abc"}
	got := index.Overlay(Annotations{Revision: "def", BaseDigest: validDigest})
	want := Annotations{BaseName: "debian", BaseDigest: validDigest, Source: "https://example.test/index", Revision: "def"}
	if got != want {
		t.Fatalf("Overlay = %+v, want %+v", got, want)
	}
}
