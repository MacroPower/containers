package release_test

import (
	"reflect"
	"testing"

	"dagger/image/release"
)

func TestVersionTags(t *testing.T) {
	t.Parallel()

	tcs := map[string]struct {
		version string
		want    []string
	}{
		"three parts": {version: "2.6.10", want: []string{"2.6.10", "2.6", "2"}},
		"two parts":   {version: "2.6", want: []string{"2.6", "2"}},
		"one part":    {version: "2", want: []string{"2"}},
	}
	for name, tc := range tcs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := release.VersionTags(tc.version); !reflect.DeepEqual(got, tc.want) {
				t.Errorf("VersionTags(%q) = %v, want %v", tc.version, got, tc.want)
			}
		})
	}
}

func TestHashFiles(t *testing.T) {
	t.Parallel()

	base := release.HashFiles(map[string]string{"a": "1", "b": "2"})
	if got := release.HashFiles(map[string]string{"b": "2", "a": "1"}); got != base {
		t.Errorf("HashFiles() = %q for equal files, want %q", got, base)
	}

	tcs := map[string]map[string]string{
		"changed contents": {"a": "1", "b": "3"},
		"renamed file":     {"a": "1", "c": "2"},
		"removed file":     {"a": "1"},
		"moved boundary":   {"a": "1b", "": "2"},
	}
	for name, files := range tcs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := release.HashFiles(files); got == base {
				t.Errorf("HashFiles(%v) = %q, want another hash", files, got)
			}
		})
	}
}

func TestDeduplicateDigests(t *testing.T) {
	t.Parallel()

	refs := []string{
		"ghcr.io/x:rolling@sha256:aaa",
		"ghcr.io/x:1@sha256:aaa",
		"ghcr.io/x:1.2@sha256:bbb",
		"no-digest",
	}
	want := []string{"ghcr.io/x:rolling@sha256:aaa", "ghcr.io/x:1.2@sha256:bbb"}
	if got := release.DeduplicateDigests(refs); !reflect.DeepEqual(got, want) {
		t.Errorf("DeduplicateDigests() = %v, want %v", got, want)
	}
}

func TestFormatDigestChecksums(t *testing.T) {
	t.Parallel()

	refs := []string{
		"ghcr.io/x:rolling@sha256:aaa",
		"ghcr.io/x:1@sha256:aaa",
		"localhost:5000/x:1@sha256:bbb",
		"localhost:5000/y@sha256:ccc",
	}
	want := "aaa  ghcr.io/x\nbbb  localhost:5000/x\nccc  localhost:5000/y\n"
	if got := release.FormatDigestChecksums(refs); got != want {
		t.Errorf("FormatDigestChecksums() = %q, want %q", got, want)
	}
}

func TestRegistryHost(t *testing.T) {
	t.Parallel()

	tcs := map[string]string{
		"ghcr.io/acme/app": "ghcr.io",
		"localhost:5000/x": "localhost:5000",
		"ghcr.io":          "ghcr.io",
	}
	for in, want := range tcs {
		if got := release.RegistryHost(in); got != want {
			t.Errorf("RegistryHost(%q) = %q, want %q", in, got, want)
		}
	}
}
