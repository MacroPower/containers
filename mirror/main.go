// Mirror copies upstream images to ghcr.io, for pipelines that reach the pull
// rate limits of the upstream registries.
package mirror

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"slices"
	"strings"

	"dagger.io/dagger/core"

	"dagger/mirror/internal/dagger/clients/image"
)

var (
	// errNotListed indicates that the list of images does not hold a name.
	errNotListed = errors.New("image not listed in mirror/images.go")
	// errDuplicate indicates that two images have the same mirror.
	errDuplicate = errors.New("duplicate mirror")
	// errNoDigest indicates that an image does not pin a digest.
	errNoDigest = errors.New("image without a digest")
	// errPlatform indicates that an image does not support a platform.
	errPlatform = errors.New("missing platform")
)

// platforms lists the platforms that each upstream image must support.
var platforms = []string{"linux/amd64", "linux/arm64"}

// Mirror copies upstream images.
type Mirror struct{}

// Names returns the names of the mirrored images as a JSON array, such as
// ["debian:13-slim"]. The workflow reads it to run one job for each image.
func (m *Mirror) Names() (string, error) {
	names := make([]string, len(images))
	for i, source := range images {
		names[i] = mirrorName(source)
	}
	out, err := json.Marshal(names)
	if err != nil {
		return "", fmt.Errorf("encode names: %w", err)
	}
	return string(out), nil
}

// Copy copies one upstream image to its mirror.
//
// +cache="never"
func (m *Mirror) Copy(
	ctx context.Context,
	// Name of the image, such as "debian:13-slim".
	name string,
	// Registry username.
	registryUsername string,
	// Registry password.
	registryPassword *core.Secret,
) error {
	for _, source := range images {
		if mirrorName(source) != name {
			continue
		}
		repository, tag, _ := strings.Cut(name, ":")
		return image.New().Copy(ctx, source, "mirror/"+repository, tag, image.ImageCopyOpts{
			RegistryUsername: registryUsername,
			RegistryPassword: registryPassword,
		})
	}
	return fmt.Errorf("%w: %s", errNotListed, name)
}

// Test verifies that each image has a mirror of its own, pins a digest, and
// supports each platform. It reads an image from the upstream registry only
// when the mirror does not hold the digest yet, to avoid the rate limits of the
// upstream registry.
//
// +check
func (m *Mirror) Test(ctx context.Context) error {
	module := image.New()
	registry, err := module.Registry(ctx)
	if err != nil {
		return fmt.Errorf("read registry: %w", err)
	}

	seen := make(map[string]bool)
	var errs []error
	for _, source := range images {
		name := mirrorName(source)
		if seen[name] {
			errs = append(errs, fmt.Errorf("%w: %s", errDuplicate, name))
			continue
		}
		seen[name] = true

		_, digest, ok := strings.Cut(source, "@")
		if !ok {
			errs = append(errs, fmt.Errorf("%w: %s", errNoDigest, source))
			continue
		}
		repository, _, _ := strings.Cut(name, ":")
		got, err := module.Platforms(ctx, registry+"/mirror/"+repository+"@"+digest)
		if err != nil {
			got, err = module.Platforms(ctx, source)
		}
		if err != nil {
			errs = append(errs, err)
			continue
		}
		for _, platform := range platforms {
			if !slices.Contains(got, platform) {
				errs = append(errs, fmt.Errorf("%w: %s does not support %s", errPlatform, source, platform))
			}
		}
	}
	return errors.Join(errs...)
}

// mirrorName returns the last path segment and the tag of an image, such as
// "debian:13-slim".
func mirrorName(source string) string {
	reference, _, _ := strings.Cut(source, "@")
	return path.Base(reference)
}
