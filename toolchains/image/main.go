// Image publishes the container images of the app modules. It pushes a
// multi-platform image under each tag of its version, signs the image with
// cosign, and reports whether the registry already holds an image. It also
// copies upstream images to the registry.
package image

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"strings"
	"time"

	"dagger.io/dagger/core"
	"golang.org/x/sync/errgroup"

	"dagger/image/release"
)

const (
	// defaultRegistry is the registry namespace that holds the images.
	defaultRegistry = "ghcr.io/macropower"

	// sourceURL is the repository that GitHub Packages links each image to.
	sourceURL = "https://github.com/MacroPower/containers"

	// vendor is the value of the vendor label.
	vendor = "macropower"

	// definitionLabel holds the hash of the files that define an image.
	definitionLabel = "io.github.macropower.containers.definition"

	// renovate: datasource=docker depName=gcr.io/go-containerregistry/crane
	craneImage = "gcr.io/go-containerregistry/crane:v0.22.1"
)

// retryDelays holds the wait before each new attempt after a rate limit.
var retryDelays = []time.Duration{5 * time.Second, 15 * time.Second, 30 * time.Second}

// errCrane indicates that a crane command failed.
var errCrane = errors.New("crane failed")

// errReadPublished indicates that crane could not read the published image.
var errReadPublished = errors.New("read published image (to publish a new image for the first time, set force)")

// generatedFiles lists the files of an app module that Dagger or Go generates.
// A Dagger update changes them, but it does not change the image.
var generatedFiles = []string{
	".dagger-generated.json", "dagger-module.toml", "dagger.gen.go",
	"cmd/", "internal/dagger/", "go.mod", "go.sum", "README.md",
}

// Image publishes container images. Create instances with [New].
type Image struct {
	// Registry namespace that holds the images, such as "ghcr.io/macropower".
	Registry string
	// Registry service that receives each push in place of the public registry.
	Service *core.Service // +private
}

// New creates an [Image] module.
func New(
	// Registry namespace that holds the images.
	// +default="ghcr.io/macropower"
	registry string,
	// Plain HTTP registry service to push to. The tests of this module set it.
	// +optional
	service *core.Service,
) *Image {
	if registry == "" {
		registry = defaultRegistry
	}
	return &Image{Registry: registry, Service: service}
}

// IsCurrent reports whether the rolling tag of an image was published from the
// same definition. It returns false when the registry does not hold the tag.
//
// +cache="never"
func (m *Image) IsCurrent(
	ctx context.Context,
	// Image name in the registry namespace, such as "ldap-debug".
	name string,
	// Source directory of the app module.
	definition *core.Directory,
	// Registry username.
	// +optional
	registryUsername string,
	// Registry password.
	// +optional
	registryPassword *core.Secret,
) (bool, error) {
	hash, err := hashDefinition(ctx, definition)
	if err != nil {
		return false, err
	}

	repository := m.Registry + "/" + name
	ctr, err := m.crane(ctx, registryUsername, registryPassword,
		core.ContainerWithExecOpts{Expect: core.ReturnTypeAny},
		"config", "--platform", "linux/amd64", repository+":"+release.RollingTag)
	if err != nil {
		return false, err
	}

	code, err := ctr.ExitCode(ctx)
	if err != nil {
		return false, fmt.Errorf("run crane: %w", err)
	}
	if code != 0 {
		stderr, err := ctr.Stderr(ctx)
		if err != nil {
			return false, fmt.Errorf("read crane output: %w", err)
		}
		if strings.Contains(stderr, "MANIFEST_UNKNOWN") {
			return false, nil
		}
		return false, fmt.Errorf("%w: %s", errReadPublished, strings.TrimSpace(stderr))
	}

	config, err := ctr.Stdout(ctx)
	if err != nil {
		return false, fmt.Errorf("read crane output: %w", err)
	}
	var published struct {
		Config struct {
			Labels map[string]string
		} `json:"config"`
	}
	if err := json.Unmarshal([]byte(config), &published); err != nil {
		return false, fmt.Errorf("parse image config: %w", err)
	}
	return published.Config.Labels[definitionLabel] == hash, nil
}

// Publish pushes the platform variants as one image under each tag of the
// version, and it signs the image when the caller sets oidcRequestToken. The
// rolling tag moves last, so a failed publish leaves it on the previous image.
// Publish returns a directory that holds digests.txt, which lists the published
// digest for actions/attest-build-provenance.
//
// +cache="never"
func (m *Image) Publish(
	ctx context.Context,
	// Image name in the registry namespace, such as "ldap-debug".
	name string,
	// Image version, such as "1.2.3".
	version string,
	// One container for each platform of the image.
	variants []*core.Container,
	// Source directory of the app module.
	definition *core.Directory,
	// Git commit that the image is built from.
	// +optional
	revision string,
	// Registry username.
	// +optional
	registryUsername string,
	// Registry password.
	// +optional
	registryPassword *core.Secret,
	// OIDC token request URL (ACTIONS_ID_TOKEN_REQUEST_URL in GitHub Actions).
	// +optional
	oidcRequestURL string,
	// Bearer token of the OIDC request (ACTIONS_ID_TOKEN_REQUEST_TOKEN in
	// GitHub Actions).
	// +optional
	oidcRequestToken *core.Secret,
) (*core.Directory, error) {
	hash, err := hashDefinition(ctx, definition)
	if err != nil {
		return nil, err
	}

	repository := m.Registry + "/" + name
	labeled := make([]*core.Container, len(variants))
	for i, variant := range variants {
		labeled[i] = withLabels(variant, name, repository, version, revision).
			WithLabel(definitionLabel, hash)
	}

	refs, err := m.push(ctx, repository, release.VersionTags(version), labeled, registryUsername, registryPassword)
	if err != nil {
		return nil, err
	}
	if oidcRequestToken != nil {
		err := signKeyless(ctx, release.DeduplicateDigests(refs), oidcRequestURL, oidcRequestToken,
			release.RegistryHost(repository), registryUsername, registryPassword)
		if err != nil {
			return nil, err
		}
	}
	rolling, err := m.push(ctx, repository, []string{release.RollingTag}, labeled, registryUsername, registryPassword)
	if err != nil {
		return nil, err
	}

	return core.NewDirectory().
		WithNewFile("digests.txt", release.FormatDigestChecksums(append(refs, rolling...))), nil
}

// Copy copies an upstream image to the registry. The copy keeps the digest and
// every platform of the upstream image.
//
// +cache="never"
func (m *Image) Copy(
	ctx context.Context,
	// Upstream image, such as "docker.io/library/debian:13-slim@sha256:...".
	source string,
	// Image name in the registry namespace, such as "mirror/debian".
	name string,
	// Tag to publish, such as "13-slim".
	tag string,
	// Registry username.
	// +optional
	registryUsername string,
	// Registry password.
	// +optional
	registryPassword *core.Secret,
) error {
	target := m.Registry + "/" + name + ":" + tag
	if _, err := m.craneOutput(ctx, registryUsername, registryPassword, "copy", source, target); err != nil {
		return fmt.Errorf("copy %s to %s: %w", source, target, err)
	}
	return nil
}

// Platforms returns the platforms of an image, such as "linux/amd64". It sends
// one request, so it uses less of a rate limit than a pull does.
//
// +cache="never"
func (m *Image) Platforms(
	ctx context.Context,
	// Image with its registry, such as "docker.io/library/debian:13-slim".
	reference string,
) ([]string, error) {
	out, err := m.craneOutput(ctx, "", nil, "manifest", reference)
	if err != nil {
		return nil, fmt.Errorf("read manifest of %s: %w", reference, err)
	}
	var index struct {
		Manifests []struct {
			Platform struct {
				OS           string
				Architecture string
			}
		}
	}
	if err := json.Unmarshal([]byte(out), &index); err != nil {
		return nil, fmt.Errorf("parse manifest of %s: %w", reference, err)
	}
	platforms := make([]string, len(index.Manifests))
	for i, manifest := range index.Manifests {
		platforms[i] = manifest.Platform.OS + "/" + manifest.Platform.Architecture
	}
	return platforms, nil
}

// craneOutput runs a crane command and returns its standard output. It runs the
// command again after a delay when a registry reports a rate limit.
func (m *Image) craneOutput(ctx context.Context, username string, password *core.Secret, args ...string) (string, error) {
	var out string
	err := release.Retry(ctx, retryDelays, func() error {
		ctr, err := m.crane(ctx, username, password, core.ContainerWithExecOpts{Expect: core.ReturnTypeAny}, args...)
		if err != nil {
			return err
		}
		code, err := ctr.ExitCode(ctx)
		if err != nil {
			return fmt.Errorf("run crane: %w", err)
		}
		if code != 0 {
			stderr, err := ctr.Stderr(ctx)
			if err != nil {
				return fmt.Errorf("read crane output: %w", err)
			}
			return fmt.Errorf("%w: %s", errCrane, strings.TrimSpace(stderr))
		}
		out, err = ctr.Stdout(ctx)
		if err != nil {
			return fmt.Errorf("read crane output: %w", err)
		}
		return nil
	})
	return out, err
}

// crane returns a container that ran a crane command with access to the
// registry.
func (m *Image) crane(
	ctx context.Context,
	username string,
	password *core.Secret,
	opts core.ContainerWithExecOpts,
	args ...string,
) (*core.Container, error) {
	host := release.RegistryHost(m.Registry)
	ctr, err := withRegistryConfig(ctx, core.NewContainer().From(craneImage), host, username, password)
	if err != nil {
		return nil, err
	}
	if m.Service != nil {
		hostname, _, _ := strings.Cut(host, ":")
		ctr = ctr.WithServiceBinding(hostname, m.Service)
		args = append(args, "--insecure")
	}
	return ctr.
		// The cache key of a command does not cover the contents of the
		// registry, so each command needs a key of its own.
		WithEnvVariable("CACHE_BUSTER", time.Now().String()).
		WithExec(append([]string{"crane"}, args...), opts), nil
}

// hashDefinition returns the hash of the files that define an image.
func hashDefinition(ctx context.Context, definition *core.Directory) (string, error) {
	definition = definition.Filter(core.DirectoryFilterOpts{Exclude: generatedFiles})
	paths, err := definition.Glob(ctx, "**/*")
	if err != nil {
		return "", fmt.Errorf("list definition: %w", err)
	}
	files := make(map[string]string)
	for _, path := range paths {
		if strings.HasSuffix(path, "/") {
			continue
		}
		files[path], err = definition.File(path).Contents(ctx)
		if err != nil {
			return "", fmt.Errorf("read definition file %s: %w", path, err)
		}
	}
	return release.HashFiles(files), nil
}

// push publishes the variants under each tag. It returns one reference with a
// digest for each tag.
func (m *Image) push(
	ctx context.Context,
	repository string,
	tags []string,
	variants []*core.Container,
	username string,
	password *core.Secret,
) ([]string, error) {
	publisher := core.NewContainer()
	if password != nil {
		publisher = publisher.WithRegistryAuth(release.RegistryHost(repository), username, password)
	}

	opts := core.ContainerPublishOpts{PlatformVariants: variants}
	if m.Service != nil {
		opts.RegistryService = m.Service
		opts.Protocol = core.RegistryProtocolHttp
	}

	refs := make([]string, len(tags))
	g, gCtx := errgroup.WithContext(ctx)
	for i, tag := range tags {
		g.Go(func() error {
			ref, err := publisher.Publish(gCtx, repository+":"+tag, opts)
			if err != nil {
				return fmt.Errorf("publish %s:%s: %w", repository, tag, err)
			}
			refs[i] = ref
			return nil
		})
	}
	if err := g.Wait(); err != nil {
		return nil, err
	}
	return refs, nil
}

// withLabels sets the OCI labels of an image.
func withLabels(ctr *core.Container, name, repository, version, revision string) *core.Container {
	ctr = ctr.
		WithLabel("org.opencontainers.image.title", name).
		WithLabel("org.opencontainers.image.url", "https://"+repository).
		WithLabel("org.opencontainers.image.source", sourceURL).
		WithLabel("org.opencontainers.image.version", version).
		WithLabel("org.opencontainers.image.vendor", vendor)
	if revision != "" {
		ctr = ctr.WithLabel("org.opencontainers.image.revision", revision)
	}
	return ctr
}
