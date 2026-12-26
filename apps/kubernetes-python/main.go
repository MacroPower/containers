// KubernetesPython builds an image that holds Python and the Kubernetes client
// library, for running scripts inside a cluster. A consumer mounts its script
// at /entrypoint.sh.
package kubernetes_python

import (
	"context"
	"errors"
	"fmt"
	"strings"

	"dagger.io/dagger/core"
	"golang.org/x/sync/errgroup"

	"dagger/kubernetes-python/internal/dagger/clients/image"
)

const (
	name = "kubernetes-python"

	// registry is the registry namespace that holds the image.
	registry = "ghcr.io/macropower"

	// rollingTag is the tag that every publish moves to the published image.
	rollingTag = "rolling"

	// sourceURL is the repository that GitHub Packages links the image to.
	sourceURL = "https://github.com/MacroPower/containers"

	// version is the version of the kubernetes package and of the image.
	// renovate: datasource=pypi depName=kubernetes
	version = "37.0.3"
	// renovate: datasource=pypi depName=requests
	requestsVersion = "2.34.2"

	// renovate: datasource=docker depName=ghcr.io/macropower/mirror/python
	baseImage = "ghcr.io/macropower/mirror/python:3.12-alpine@sha256:3ed2b2d6f92e4b4fce1ae0ea0e6759f05799626387ec288962e947565ab7d3dc"
)

// errVersion indicates that the image holds another version than its tag.
var errVersion = errors.New("unexpected kubernetes client version")

// platforms lists the platforms of the published image.
var platforms = []core.Platform{"linux/amd64", "linux/arm64"}

// KubernetesPython builds, tests, and publishes the kubernetes-python image.
type KubernetesPython struct{}

// Build returns the image for one platform.
func (m *KubernetesPython) Build(
	// Platform to build for, which defaults to the platform of the engine.
	// +optional
	platform core.Platform,
) *core.Container {
	return core.NewContainer(core.ContainerOpts{Platform: platform}).
		From(baseImage).
		WithExec([]string{
			"pip", "install", "--no-cache-dir",
			"kubernetes==" + version,
			"requests==" + requestsVersion,
		}).
		WithFile("/entrypoint.sh",
			core.NewCurrentModule().Source().File("entrypoint.sh"),
			core.ContainerWithFileOpts{Permissions: 0o755}).
		WithEntrypoint([]string{"/bin/sh", "--"}).
		WithDefaultArgs([]string{"/entrypoint.sh"})
}

// Test verifies each platform of the image. A script mounted at /entrypoint.sh
// must run, import the installed packages, and find the client at the version
// of the image tag.
//
// +check
func (m *KubernetesPython) Test(ctx context.Context) error {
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
func (m *KubernetesPython) testPlatform(ctx context.Context, platform core.Platform) error {
	script := `python -c 'import requests, kubernetes; print(kubernetes.__version__)'`
	out, err := m.Build(platform).
		WithNewFile("/entrypoint.sh", script).
		WithExec(nil, core.ContainerWithExecOpts{UseEntrypoint: true}).
		Stdout(ctx)
	if err != nil {
		return fmt.Errorf("run entrypoint: %w", err)
	}
	if got := strings.TrimSpace(out); got != version {
		return fmt.Errorf("%w: want %s, got %q", errVersion, version, got)
	}
	return nil
}

// Publish tests and pushes the image under each tag of the version, and it signs
// the image when the caller sets oidcRequestToken. It returns a directory that
// holds digests.txt, which lists the published digest. The directory is empty
// when the published image already has the same definition.
//
// +cache="never"
func (m *KubernetesPython) Publish(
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
