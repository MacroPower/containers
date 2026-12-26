// Package tests publishes a fixture image to a registry service and reads the
// result back. Signing needs an OIDC token of GitHub Actions, so these tests
// do not cover it.
package tests

import (
	"context"
	"errors"
	"fmt"
	"slices"
	"strings"
	"time"

	"dagger.io/dagger/core"

	"dagger/tests/internal/dagger/clients/image"
)

const (
	// renovate: datasource=docker depName=ghcr.io/macropower/mirror/registry
	registryImage = "ghcr.io/macropower/mirror/registry:3@sha256:b16f50434f3fc0f545c4b340b166b0d80f229c027859729bff1407396d006586"
	// renovate: datasource=docker depName=gcr.io/go-containerregistry/crane
	craneImage = "gcr.io/go-containerregistry/crane:v0.22.1"
	// renovate: datasource=docker depName=ghcr.io/macropower/mirror/debian
	fixtureImage = "ghcr.io/macropower/mirror/debian:13-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979"

	// htpasswd holds the bcrypt hash of password for the user "fixture".
	username = "fixture"
	password = "fixture-password"
	htpasswd = username + ":$2b$05$71s7QoTw5o5olWLssGTtN.rxNtlWJdNuq3KeAhI1LWROds7BopcdS"

	registry   = "registry:5000/acme"
	repository = registry + "/fixture"
)

// errUnexpected indicates that a published image differs from the fixture.
var errUnexpected = errors.New("unexpected result")

// Tests exercises the image module.
type Tests struct{}

// All runs every test and reports the first failure.
//
// +check
func (t *Tests) All(ctx context.Context) error {
	service := core.NewContainer().
		From(registryImage).
		WithExposedPort(5000).
		AsService(core.ContainerAsServiceOpts{UseEntrypoint: true})
	// The registry loses its images when the service stops, so the service
	// runs until the last read.
	if _, err := service.Start(ctx); err != nil {
		return fmt.Errorf("start registry: %w", err)
	}
	defer service.Stop(ctx) //nolint:errcheck // The session stops the service too.

	module := image.New(image.ImageOpts{Registry: registry, Service: service})
	definition := core.NewDirectory().WithNewFile("main.go", "package fixture")

	if err := expectCurrent(ctx, module, definition, false); err != nil {
		return fmt.Errorf("before the first publish: %w", err)
	}
	if err := publish(ctx, module, service, definition); err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	if err := expectCurrent(ctx, module, definition, true); err != nil {
		return fmt.Errorf("same definition: %w", err)
	}
	generated := definition.WithNewFile("dagger.gen.go", "package fixture")
	if err := expectCurrent(ctx, module, generated, true); err != nil {
		return fmt.Errorf("changed generated file: %w", err)
	}
	changed := definition.WithNewFile("entrypoint.sh", "true")
	if err := expectCurrent(ctx, module, changed, false); err != nil {
		return fmt.Errorf("changed definition: %w", err)
	}
	if err := copyImage(ctx, module, service); err != nil {
		return fmt.Errorf("copy: %w", err)
	}
	if err := login(ctx, definition); err != nil {
		return fmt.Errorf("login: %w", err)
	}
	return nil
}

// login verifies that each push and each read sends the registry credentials.
func login(ctx context.Context, definition *core.Directory) error {
	service := core.NewContainer().
		From(registryImage).
		WithNewFile("/auth/htpasswd", htpasswd).
		WithEnvVariable("REGISTRY_AUTH", "htpasswd").
		WithEnvVariable("REGISTRY_AUTH_HTPASSWD_REALM", "fixture").
		WithEnvVariable("REGISTRY_AUTH_HTPASSWD_PATH", "/auth/htpasswd").
		WithExposedPort(5000).
		AsService(core.ContainerAsServiceOpts{UseEntrypoint: true})
	if _, err := service.Start(ctx); err != nil {
		return fmt.Errorf("start registry: %w", err)
	}
	defer service.Stop(ctx) //nolint:errcheck // The session stops the service too.

	module := image.New(image.ImageOpts{Registry: registry, Service: service})
	secret := core.SetSecret("fixture-password", password)

	if err := module.Copy(ctx, registryImage, "mirror/registry", "3"); err == nil {
		return fmt.Errorf("%w: copy without credentials passed", errUnexpected)
	}
	err := module.Copy(ctx, registryImage, "mirror/registry", "3", image.ImageCopyOpts{
		RegistryUsername: username,
		RegistryPassword: secret,
	})
	if err != nil {
		return err
	}

	variants := []*core.Container{core.NewContainer().From(fixtureImage)}
	_, err = module.Publish("fixture", "1.2.3", variants, definition, image.ImagePublishOpts{
		RegistryUsername: username,
		RegistryPassword: secret,
	}).Entries(ctx)
	if err != nil {
		return fmt.Errorf("publish: %w", err)
	}
	current, err := module.IsCurrent(ctx, "fixture", definition, image.ImageIsCurrentOpts{
		RegistryUsername: username,
		RegistryPassword: secret,
	})
	if err != nil {
		return err
	}
	if !current {
		return fmt.Errorf("%w: the published image is not current", errUnexpected)
	}
	return nil
}

// copyImage copies an upstream image and verifies that the copy has the same
// digest.
func copyImage(ctx context.Context, module *image.Image, service *core.Service) error {
	if err := module.Copy(ctx, registryImage, "mirror/registry", "3"); err != nil {
		return err
	}
	want, err := crane(ctx, service, "digest", registryImage)
	if err != nil {
		return fmt.Errorf("read upstream digest: %w", err)
	}
	got, err := crane(ctx, service, "digest", registry+"/mirror/registry:3")
	if err != nil {
		return fmt.Errorf("read digest of the copy: %w", err)
	}
	if got != want {
		return fmt.Errorf("%w: digest %s, want %s", errUnexpected, got, want)
	}

	platforms, err := module.Platforms(ctx, registry+"/mirror/registry:3")
	if err != nil {
		return err
	}
	for _, platform := range []string{"linux/amd64", "linux/arm64"} {
		if !slices.Contains(platforms, platform) {
			return fmt.Errorf("%w: platforms %v do not contain %s", errUnexpected, platforms, platform)
		}
	}
	return nil
}

// expectCurrent verifies the result of IsCurrent for a definition.
func expectCurrent(ctx context.Context, module *image.Image, definition *core.Directory, want bool) error {
	got, err := module.IsCurrent(ctx, "fixture", definition)
	if err != nil {
		return err
	}
	if got != want {
		return fmt.Errorf("%w: current is %t, want %t", errUnexpected, got, want)
	}
	return nil
}

// publish publishes the fixture. It then verifies the tags, the platforms, the
// labels, and the checksums file.
func publish(ctx context.Context, module *image.Image, service *core.Service, definition *core.Directory) error {
	variants := []*core.Container{
		core.NewContainer(core.ContainerOpts{Platform: "linux/amd64"}).From(fixtureImage),
		core.NewContainer(core.ContainerOpts{Platform: "linux/arm64"}).From(fixtureImage),
	}
	checksums, err := module.
		Publish("fixture", "1.2.3", variants, definition, image.ImagePublishOpts{Revision: "abc123"}).
		File("digests.txt").
		Contents(ctx)
	if err != nil {
		return fmt.Errorf("publish fixture: %w", err)
	}

	tags, err := crane(ctx, service, "ls", repository)
	if err != nil {
		return fmt.Errorf("list tags: %w", err)
	}
	got := strings.Fields(tags)
	slices.Sort(got)
	if want := []string{"1", "1.2", "1.2.3", "rolling"}; !slices.Equal(got, want) {
		return fmt.Errorf("%w: tags %v, want %v", errUnexpected, got, want)
	}

	for _, tag := range got {
		digest, err := crane(ctx, service, "digest", repository+":"+tag)
		if err != nil {
			return fmt.Errorf("read digest of %s: %w", tag, err)
		}
		if want := strings.TrimPrefix(digest, "sha256:") + "  " + repository + "\n"; checksums != want {
			return fmt.Errorf("%w: checksums %q, want %q for tag %s", errUnexpected, checksums, want, tag)
		}
	}

	for _, platform := range []string{"linux/amd64", "linux/arm64"} {
		config, err := crane(ctx, service, "config", "--platform", platform, repository+":1.2.3")
		if err != nil {
			return fmt.Errorf("read config of %s: %w", platform, err)
		}
		_, arch, _ := strings.Cut(platform, "/")
		for _, want := range []string{
			`"architecture":"` + arch + `"`,
			`"org.opencontainers.image.version":"1.2.3"`,
			`"org.opencontainers.image.revision":"abc123"`,
			`"org.opencontainers.image.source":"https://github.com/MacroPower/containers"`,
		} {
			if !strings.Contains(config, want) {
				return fmt.Errorf("%w: config of %s does not contain %s: %s", errUnexpected, platform, want, config)
			}
		}
	}
	return nil
}

// crane runs a crane command against the registry service.
func crane(ctx context.Context, service *core.Service, args ...string) (string, error) {
	out, err := core.NewContainer().
		From(craneImage).
		WithServiceBinding("registry", service).
		// The cache key of a command does not cover the contents of the
		// registry, so each read needs a key of its own.
		WithEnvVariable("CACHE_BUSTER", time.Now().String()).
		WithExec(append([]string{"crane"}, append(args, "--insecure")...)).
		Stdout(ctx)
	return strings.TrimSpace(out), err
}
