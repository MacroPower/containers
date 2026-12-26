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

	// version is the version of the kubernetes package and of the image.
	version         = "37.0.3" // renovate: datasource=pypi depName=kubernetes
	requestsVersion = "2.34.2" // renovate: datasource=pypi depName=requests

	baseImage = "public.ecr.aws/docker/library/python:3.15-alpine@sha256:13776e2caf0d34b5e76aedb7cec8682d4912b694e2cfda15ec7391124c1d211b" // renovate: datasource=docker depName=public.ecr.aws/docker/library/python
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
	definition := core.NewCurrentModule().Source()
	if !force {
		current, err := image.New().IsCurrent(ctx, name, definition, image.ImageIsCurrentOpts{
			RegistryUsername: registryUsername,
			RegistryPassword: registryPassword,
		})
		if err != nil {
			return nil, fmt.Errorf("compare with published image: %w", err)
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
		variants[i] = m.Build(platform)
	}
	return image.New().Publish(name, version, variants, definition, image.ImagePublishOpts{
		Revision:         revision,
		RegistryUsername: registryUsername,
		RegistryPassword: registryPassword,
		OidcRequestURL:   oidcRequestURL,
		OidcRequestToken: oidcRequestToken,
	}), nil
}
