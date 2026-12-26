// Ci holds the checks that cover the whole repository and the vulnerability
// scan of the images. The module of each app holds the test of that app.
package ci

import (
	"context"
	"errors"
	"fmt"
	"path"
	"regexp"

	"dagger.io/dagger/core"

	"dagger/ci/internal/dagger/clients/security"
	"dagger/ci/internal/dagger/clients/zizmor"
)

const (
	// cacheNamespace prefixes the cache volumes of this module.
	cacheNamespace = "github.com/MacroPower/containers/ci"

	// ownRegistry is the registry namespace that this repository publishes to.
	// The split literal keeps LintCircular from matching this line.
	ownRegistry = "ghcr.io/" + "macropower/"

	// toolchainRepo holds the remote toolchains that this module imports.
	toolchainRepo = "github.com/MacroPower/x"

	renovateConfig  = ".github/renovate.json5"
	renovateImage   = "public.ecr.aws/docker/library/node:24-slim" // renovate: datasource=docker depName=public.ecr.aws/docker/library/node
	renovateVersion = "45.49.13"                                   // renovate: datasource=npm depName=renovate
)

var (
	// errCircular indicates that the pipeline uses an image that it publishes.
	errCircular = errors.New("circular image dependency")
	// errNoCommit indicates that a generated client does not name the commit
	// of its toolchain.
	errNoCommit = errors.New("toolchain commit not found")
)

// toolchainCommit matches the commit in the source links of a generated client.
var toolchainCommit = regexp.MustCompile(regexp.QuoteMeta(toolchainRepo) + `/tree/([0-9a-f]{40})/`)

// Ci provides the checks of the repository. Create instances with [New].
type Ci struct {
	// Source directory of the repository.
	Source *core.Directory // +private
}

// New creates a [Ci] module.
func New(
	// Source directory of the repository.
	// +defaultPath="/"
	// +ignore=[".git", ".claude", ".worktrees", ".devbox", ".task", ".tmp"]
	source *core.Directory,
) *Ci {
	return &Ci{Source: source}
}

// LintCircular verifies that the pipeline does not use an image that this
// repository publishes. Such an image could break the pipeline that has to
// replace it. The check searches the Go code of this repository, and the code
// of each remote toolchain at the commit that this module runs.
//
// +check
func (m *Ci) LintCircular(ctx context.Context) error {
	if err := searchOwnImages(ctx, "this repository", m.Source); err != nil {
		return err
	}

	clients := core.NewCurrentModule().Source().Directory("internal/dagger/clients")
	files, err := clients.Glob(ctx, "*/*.gen.go")
	if err != nil {
		return fmt.Errorf("list clients: %w", err)
	}
	commits := make(map[string]string)
	for _, file := range files {
		name := path.Dir(file)
		if _, ok := commits[name]; !ok {
			commits[name] = ""
		}
		contents, err := clients.File(file).Contents(ctx)
		if err != nil {
			return fmt.Errorf("read client %s: %w", file, err)
		}
		if match := toolchainCommit.FindStringSubmatch(contents); match != nil {
			commits[name] = match[1]
		}
	}
	for name, commit := range commits {
		if commit == "" {
			return fmt.Errorf("%w: client %s", errNoCommit, name)
		}
		dir := "toolchains/" + name
		source := core.Git("https://" + toolchainRepo).Commit(commit).Tree().Directory(dir)
		if err := searchOwnImages(ctx, toolchainRepo+"/"+dir, source); err != nil {
			return err
		}
	}
	return nil
}

// searchOwnImages returns [errCircular] when Go code in the source names an
// image of [ownRegistry].
func searchOwnImages(ctx context.Context, name string, source *core.Directory) error {
	results, err := source.Search(ctx, ownRegistry, core.DirectorySearchOpts{
		Globs:       []string{"**/*.go"},
		Literal:     true,
		Insensitive: true,
	})
	if err != nil {
		return fmt.Errorf("search %s: %w", name, err)
	}
	for _, result := range results {
		file, err := result.FilePath(ctx)
		if err != nil {
			return fmt.Errorf("read search result: %w", err)
		}
		line, err := result.LineNumber(ctx)
		if err != nil {
			return fmt.Errorf("read search result: %w", err)
		}
		return fmt.Errorf("%w: %s uses an image of %s at %s:%d", errCircular, name, ownRegistry, file, line)
	}
	return nil
}

// LintActions runs zizmor on the GitHub Actions workflows.
//
// +check
func (m *Ci) LintActions(ctx context.Context) error {
	failure, err := zizmor.New(zizmor.ZizmorOpts{Source: m.Source}).Lint().Error(ctx)
	if err != nil {
		return fmt.Errorf("run zizmor: %w", err)
	}
	if failure == nil {
		return nil
	}
	message, err := failure.Message(ctx)
	if err != nil {
		return fmt.Errorf("read zizmor failure: %w", err)
	}
	return errors.New(message)
}

// LintRenovate validates the Renovate configuration.
//
// +check
func (m *Ci) LintRenovate(ctx context.Context) error {
	_, err := core.NewContainer().
		From(renovateImage).
		WithMountedCache("/root/.npm", core.NewCacheVolume(cacheNamespace+":npm")).
		WithExec([]string{"npm", "install", "-g", "renovate@" + renovateVersion}).
		WithMountedFile("/src/"+renovateConfig, m.Source.File(renovateConfig)).
		WithWorkdir("/src").
		WithExec([]string{"renovate-config-validator", "--strict", "--no-global", renovateConfig}).
		Sync(ctx)
	return err
}

// ScanImage scans an image for known vulnerabilities and returns the results as
// a SARIF file for GitHub Code Scanning. Findings do not fail the scan.
func (m *Ci) ScanImage(
	// Image to scan.
	image *core.Container,
) *core.File {
	return security.New(security.SecurityOpts{
		Source:         m.Source,
		CacheNamespace: cacheNamespace + ":security",
	}).ScanImageSarif(image)
}
