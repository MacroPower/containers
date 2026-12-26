// Package release derives image tags and formats image digests. It does not
// import Dagger, so `go test` runs its tests without an engine.
package release

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"maps"
	"slices"
	"strings"
)

// RollingTag is the tag that every publish moves to the published image.
const RollingTag = "rolling"

// VersionTags returns the version and each shorter prefix of it. For example,
// "1.2.3" yields "1.2.3", "1.2", and "1".
func VersionTags(version string) []string {
	var tags []string
	parts := strings.Split(version, ".")
	for i := len(parts); i > 0; i-- {
		tags = append(tags, strings.Join(parts[:i], "."))
	}
	return tags
}

// HashFiles returns a hex-encoded sha256 hash of files, which maps each path to
// its contents.
func HashFiles(files map[string]string) string {
	var b strings.Builder
	for _, path := range slices.Sorted(maps.Keys(files)) {
		// The lengths keep two sets of files from joining to the same bytes.
		fmt.Fprintf(&b, "%d %s %d %s", len(path), path, len(files[path]), files[path])
	}
	hash := sha256.Sum256([]byte(b.String()))
	return hex.EncodeToString(hash[:])
}

// DeduplicateDigests returns the first reference to each sha256 digest. It
// drops each reference that does not have a digest.
func DeduplicateDigests(refs []string) []string {
	seen := make(map[string]bool)
	var unique []string
	for _, ref := range refs {
		_, digest, ok := strings.Cut(ref, "@sha256:")
		if !ok || seen[digest] {
			continue
		}
		seen[digest] = true
		unique = append(unique, ref)
	}
	return unique
}

// FormatDigestChecksums converts references of the form
// "registry/image:tag@sha256:hex" to the lines that the subject-checksums input
// of actions/attest-build-provenance reads. Each digest yields one
// "hex  registry/image" line. The line omits the tag, because an attestation
// describes a digest.
func FormatDigestChecksums(refs []string) string {
	var b strings.Builder
	for _, ref := range DeduplicateDigests(refs) {
		name, digest, _ := strings.Cut(ref, "@sha256:")
		fmt.Fprintf(&b, "%s  %s\n", digest, trimTag(name))
	}
	return b.String()
}

// RegistryHost returns the host and the optional port of an image repository.
// For example, "ghcr.io/acme/app" yields "ghcr.io".
func RegistryHost(repository string) string {
	host, _, _ := strings.Cut(repository, "/")
	return host
}

// trimTag removes the tag from an image name. A colon before the last slash
// belongs to the port of the registry.
func trimTag(name string) string {
	if i := strings.LastIndex(name, ":"); i > strings.LastIndex(name, "/") {
		return name[:i]
	}
	return name
}
