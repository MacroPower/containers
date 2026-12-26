// LdapDebug builds an image that holds the OpenLDAP command-line tools, for
// debugging LDAP connections from inside a cluster.
package ldap_debug

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"dagger.io/dagger/core"
	"golang.org/x/sync/errgroup"

	"dagger/ldap-debug/internal/dagger/clients/image"
)

const (
	name = "ldap-debug"

	// registry is the registry namespace that holds the image.
	registry = "ghcr.io/macropower"

	// rollingTag is the tag that every publish moves to the published image.
	rollingTag = "rolling"

	// sourceURL is the repository that GitHub Packages links the image to.
	sourceURL = "https://github.com/MacroPower/containers"

	// version is the upstream version of the ldap-utils package. The Debian
	// release of baseImage must ship this version.
	// renovate: datasource=deb depName=ldap-utils
	version = "2.6.10"

	// renovate: datasource=docker depName=ghcr.io/macropower/mirror/debian
	baseImage = "ghcr.io/macropower/mirror/debian:13-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979"
)

// errVersion indicates that the image holds another version than its tag.
var errVersion = errors.New("unexpected ldap-utils version")

// platforms lists the platforms of the published image.
var platforms = []core.Platform{"linux/amd64", "linux/arm64"}

// LdapDebug builds, tests, and publishes the ldap-debug image.
type LdapDebug struct{}

// Build returns the image for one platform.
func (m *LdapDebug) Build(
	// Platform to build for, which defaults to the platform of the engine.
	// +optional
	platform core.Platform,
) *core.Container {
	return core.NewContainer(core.ContainerOpts{Platform: platform}).
		From(baseImage).
		// The version pattern omits the Debian revision, so a security update
		// of the package does not break the build. A new upstream version
		// does.
		WithExec([]string{
			"sh", "-c",
			"apt-get update && apt-get install -y 'ldap-utils=" + version + "+*' && rm -rf /var/lib/apt/lists/*",
		}).
		WithDefaultArgs([]string{"bash"})
}

// Test verifies on each platform that ldapsearch runs and reports the version of
// the image tag.
//
// +check
func (m *LdapDebug) Test(ctx context.Context) error {
	g, gCtx := errgroup.WithContext(ctx)
	for _, platform := range platforms {
		g.Go(func() error {
			if err := m.testPlatform(gCtx, platform); err != nil {
				return fmt.Errorf("test %s: %w", platform, err)
			}
			return nil
		})
	}
	return g.Wait()
}

// testPlatform tests the image of one platform.
func (m *LdapDebug) testPlatform(ctx context.Context, platform core.Platform) error {
	// ldapsearch prints its version to stderr.
	out, err := m.Build(platform).WithExec([]string{"ldapsearch", "-VV"}).Stderr(ctx)
	if err != nil {
		return fmt.Errorf("run ldapsearch: %w", err)
	}
	if !strings.Contains(out, "ldapsearch "+version+"+") {
		return fmt.Errorf("%w: want %s, got %q", errVersion, version, out)
	}
	return nil
}

// Publish tests and pushes the image under each tag of the version, and it signs
// the image when the caller sets oidcRequestToken. It returns a directory that
// holds digests.txt, which lists the published digest. The directory is empty
// when the published image already has the same definition.
//
// +cache="never"
func (m *LdapDebug) Publish(
	ctx context.Context,
	// Registry username.
	registryUsername string,
	// Registry password.
	registryPassword *core.Secret,
	// Publish the image even when its definition did not change.
	// +optional
	force bool,
	// Git commit that the image is built from.
	// +optional
	revision string,
	// OIDC token request URL (ACTIONS_ID_TOKEN_REQUEST_URL in GitHub Actions).
	// +optional
	oidcRequestURL string,
	// Bearer token of the OIDC request (ACTIONS_ID_TOKEN_REQUEST_TOKEN in
	// GitHub Actions).
	// +optional
	oidcRequestToken *core.Secret,
) (*core.Directory, error) {
	module := image.New()
	repository := registry + "/" + name
	definition := core.NewCurrentModule().Source()
	if !force {
		current, err := module.IsCurrent(ctx, repository+":"+rollingTag, definition, image.ImageIsCurrentOpts{
			RegistryUsername: registryUsername,
			RegistryPassword: registryPassword,
		})
		if err != nil {
			return nil, fmt.Errorf("compare with published image (to publish a new image for the first time, set force): %w", err)
		}
		if current {
			return core.NewDirectory(), nil
		}
	}

	if err := m.Test(ctx); err != nil {
		return nil, err
	}

	variants := make([]*core.Container, len(platforms))
	for i, platform := range platforms {
		variants[i] = module.WithMetadata(m.Build(platform), image.ImageWithMetadataOpts{
			Title:    name,
			Source:   sourceURL,
			URL:      "https://" + repository,
			Version:  version,
			Revision: revision,
			Vendor:   "macropower",
		})
	}
	tags, err := module.VersionTags(ctx, version, image.ImageVersionTagsOpts{Rolling: rollingTag})
	if err != nil {
		return nil, fmt.Errorf("derive tags: %w", err)
	}
	refs, err := module.Publish(ctx, repository, tags, variants, image.ImagePublishOpts{
		Definition:       definition,
		RegistryUsername: registryUsername,
		RegistryPassword: registryPassword,
		OidcRequestURL:   oidcRequestURL,
		OidcRequestToken: oidcRequestToken,
	})
	if err != nil {
		return nil, err
	}
	checksums, err := module.FormatDigestChecksums(ctx, refs)
	if err != nil {
		return nil, fmt.Errorf("format checksums: %w", err)
	}
	return core.NewDirectory().WithNewFile("digests.txt", checksums), nil
}
