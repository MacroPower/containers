package ci

import "testing"

func TestUsesOwnImage(t *testing.T) {
	t.Parallel()

	const digest = "@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979"

	tcs := map[string]struct {
		file string
		line string
		want bool
	}{
		"built image":              {file: "apps/a/main.go", line: `"` + ownRegistry + `ldap-debug:2.6.10"`, want: true},
		"built image with digest":  {file: "apps/a/main.go", line: `"` + ownRegistry + `ldap-debug` + digest + `"`, want: true},
		"mirror without a digest":  {file: "apps/a/main.go", line: `"` + ownRegistry + `mirror/debian:13-slim"`, want: true},
		"mirror with a digest":     {file: "apps/a/main.go", line: `"` + ownRegistry + `mirror/debian:13-slim` + digest + `"`},
		"both on one line":         {file: "apps/a/main.go", line: `"` + ownRegistry + `mirror/a` + digest + `", "` + ownRegistry + `b"`, want: true},
		"mirror in mirror module":  {file: "mirror/images.go", line: `"` + ownRegistry + `mirror/debian:13-slim` + digest + `"`, want: true},
		"mirror in image module":   {file: "toolchains/image/main.go", line: `"` + ownRegistry + `mirror/debian` + digest + `"`, want: true},
		"mirror in image tests":    {file: "toolchains/image/tests/main.go", line: `"` + ownRegistry + `mirror/debian` + digest + `"`},
		"Renovate comment":         {file: "apps/a/main.go", line: "\t// renovate: datasource=docker depName=" + ownRegistry + "mirror/debian"},
		"comment after a mirror":   {file: "toolchains/image/tests/main.go", line: `"` + ownRegistry + `mirror/a` + digest + `" // renovate: datasource=docker depName=` + ownRegistry + `mirror/a`},
		"comment after an image":   {file: "apps/a/main.go", line: `"` + ownRegistry + `ldap-debug:2.6.10" // renovate: datasource=pypi depName=a`, want: true},
		"image of another project": {file: "apps/a/main.go", line: `"ghcr.io/zizmorcore/zizmor:1.33.1"`},
	}
	for name, tc := range tcs {
		t.Run(name, func(t *testing.T) {
			t.Parallel()

			if got := usesOwnImage(tc.file, tc.line); got != tc.want {
				t.Errorf("usesOwnImage(%q, %q) = %t, want %t", tc.file, tc.line, got, tc.want)
			}
		})
	}
}
