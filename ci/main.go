// Ci holds the checks that cover the whole repository and the vulnerability
// scan of the images. The module of each app holds the test of that app.
package ci

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"path"
	"regexp"
	"slices"
	"strings"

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

	// upstreamOnly matches the modules that push the mirrors. They must not
	// use a mirror, because they have to work when the mirrors are missing.
	// The image toolchain is in toolchainRepo.
	upstreamOnly = `^(mirror|toolchains/image)/[^/]+\.go$`

	// toolchainRepo holds the remote toolchains that the modules import.
	toolchainRepo = "github.com/MacroPower/x"

	// Docker Hub is the only registry that publishes this image.
	// renovate: datasource=docker depName=docker.io/golangci/golangci-lint
	golangciImage = "docker.io/golangci/golangci-lint:v2.16.0-alpine"

	// packagesURL is the page that lists the published images.
	packagesURL = "https://github.com/MacroPower/containers/pkgs/container"

	readmeFile = "README.md"
	tableStart = "<!-- images:start -->"
	tableEnd   = "<!-- images:end -->"

	renovateConfig = ".github/renovate.json5"
	// renovate: datasource=docker depName=ghcr.io/macropower/mirror/node
	renovateImage = "ghcr.io/macropower/mirror/node:24-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202"
	// renovate: datasource=npm depName=renovate
	renovateVersion = "45.49.13"
)

var (
	// errCircular indicates that the pipeline uses an image that it publishes.
	errCircular = errors.New("circular image dependency")
	// errNoCommit indicates that a generated client does not name the commit
	// of its toolchain.
	errNoCommit = errors.New("toolchain commit not found")
	// errNoMarkers indicates that the README has no place for the table.
	errNoMarkers = errors.New("image table markers not found")
)

// pinnedMirror matches a mirror that pins a digest. The digest makes it identical
// to the upstream image, so a build of this repository cannot break it.
var pinnedMirror = regexp.MustCompile(regexp.QuoteMeta(ownRegistry) + `mirror/[^"@\s]+@sha256:[0-9a-f]{64}`)

// upstreamOnlyFile is the compiled form of upstreamOnly.
var upstreamOnlyFile = regexp.MustCompile(upstreamOnly)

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
// repository builds. Such an image could break the pipeline that has to replace
// it. Mirrors that pin a digest are identical to the upstream image, so the
// check accepts them outside the modules that push the mirrors. It searches the
// Go code of this repository, and the code of each remote toolchain at the
// commit that a module of this repository runs.
//
// +check
func (m *Ci) LintCircular(ctx context.Context) error {
	if err := searchOwnImages(ctx, "this repository", m.Source, "."); err != nil {
		return err
	}

	files, err := m.Source.Glob(ctx, "**/internal/dagger/clients/*/*.gen.go")
	if err != nil {
		return fmt.Errorf("list clients: %w", err)
	}
	commits := make(map[string]string)
	for _, file := range files {
		client := path.Dir(file)
		if _, ok := commits[client]; !ok {
			commits[client] = ""
		}
		contents, err := m.Source.File(file).Contents(ctx)
		if err != nil {
			return fmt.Errorf("read client %s: %w", file, err)
		}
		if match := toolchainCommit.FindStringSubmatch(contents); match != nil {
			commits[client] = match[1]
		}
	}

	// Several modules can import the same commit of a toolchain, and one search
	// covers all of them.
	type toolchain struct{ dir, commit string }
	searched := make(map[toolchain]bool)
	for client, commit := range commits {
		if commit == "" {
			return fmt.Errorf("%w: client %s", errNoCommit, client)
		}
		t := toolchain{dir: "toolchains/" + path.Base(client), commit: commit}
		if searched[t] {
			continue
		}
		searched[t] = true
		tree := core.Git("https://" + toolchainRepo).Commit(commit).Tree()
		if err := searchOwnImages(ctx, toolchainRepo, tree, t.dir); err != nil {
			return err
		}
	}
	return nil
}

// searchOwnImages returns [errCircular] when Go code in a directory of the
// repository names an image of [ownRegistry] that is not a pinned mirror.
func searchOwnImages(ctx context.Context, name string, repository *core.Directory, dir string) error {
	results, err := repository.Directory(dir).Search(ctx, ownRegistry, core.DirectorySearchOpts{
		Globs:       []string{"**/*.go"},
		Literal:     true,
		Insensitive: true,
	})
	if err != nil {
		return fmt.Errorf("search %s of %s: %w", dir, name, err)
	}

	var errs []error
	for _, result := range results {
		file, err := result.FilePath(ctx)
		if err != nil {
			return fmt.Errorf("read search result: %w", err)
		}
		file = path.Join(dir, file)
		line, err := result.LineNumber(ctx)
		if err != nil {
			return fmt.Errorf("read search result: %w", err)
		}
		text, err := result.MatchedLines(ctx)
		if err != nil {
			return fmt.Errorf("read search result: %w", err)
		}
		if usesOwnImage(file, text) {
			errs = append(errs, fmt.Errorf("%w: %s at %s:%d: %s", errCircular, name, file, line, strings.TrimSpace(text)))
		}
	}
	return errors.Join(errs...)
}

// usesOwnImage reports whether a line of Go code names an image that the
// pipeline must not use.
func usesOwnImage(file, line string) bool {
	// The comment repeats the name of the image that it follows or precedes.
	line, _, _ = strings.Cut(line, "// renovate: ")
	if !upstreamOnlyFile.MatchString(file) {
		line = pinnedMirror.ReplaceAllString(line, "")
	}
	return strings.Contains(strings.ToLower(line), ownRegistry)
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

// LintGo runs golangci-lint on each Dagger module.
//
// +check
func (m *Ci) LintGo(ctx context.Context) error {
	return m.runInModules(ctx, "golangci-lint", "run")
}

// TestGo runs the Go tests of each Dagger module.
//
// +check
func (m *Ci) TestGo(ctx context.Context) error {
	return m.runInModules(ctx, "go", "test", "./...")
}

// runInModules runs a command in the directory of each Dagger module.
func (m *Ci) runInModules(ctx context.Context, args ...string) error {
	manifests, err := m.Source.Glob(ctx, "**/dagger-module.toml")
	if err != nil {
		return fmt.Errorf("list modules: %w", err)
	}
	ctr := core.NewContainer().
		From(golangciImage).
		WithMountedCache("/go/pkg/mod", core.NewCacheVolume(cacheNamespace+":gomod")).
		WithMountedCache("/root/.cache", core.NewCacheVolume(cacheNamespace+":gocache")).
		WithMountedDirectory("/src", m.Source)

	// The modules share most of their dependencies, so they run one at a time.
	// The first one fills the build cache for the others. Parallel runs on a
	// cold cache compile the dependencies again for each module.
	var errs []error
	for _, manifest := range manifests {
		module := path.Dir(manifest)
		if _, err := ctr.WithWorkdir("/src/" + module).WithExec(args).Sync(ctx); err != nil {
			errs = append(errs, fmt.Errorf("%s: %w", module, err))
		}
	}
	return errors.Join(errs...)
}

// Apps returns the names of the app modules as a JSON array. The workflows
// read it to run one job for each app.
func (m *Ci) Apps(ctx context.Context) (string, error) {
	names, err := m.appNames(ctx)
	if err != nil {
		return "", err
	}
	out, err := json.Marshal(names)
	if err != nil {
		return "", fmt.Errorf("encode names: %w", err)
	}
	return string(out), nil
}

// appNames returns the sorted names of the app modules.
func (m *Ci) appNames(ctx context.Context) ([]string, error) {
	manifests, err := m.Source.Glob(ctx, "apps/*/dagger-module.toml")
	if err != nil {
		return nil, fmt.Errorf("list apps: %w", err)
	}
	names := make([]string, len(manifests))
	for i, manifest := range manifests {
		names[i] = path.Base(path.Dir(manifest))
	}
	slices.Sort(names)
	return names, nil
}

// Readme writes the table of images between the markers in README.md.
//
// +generate
func (m *Ci) Readme(ctx context.Context) (*core.Changeset, error) {
	readme, err := m.Source.File(readmeFile).Contents(ctx)
	if err != nil {
		return nil, fmt.Errorf("read %s: %w", readmeFile, err)
	}
	before, rest, foundStart := strings.Cut(readme, tableStart)
	_, after, foundEnd := strings.Cut(rest, tableEnd)
	if !foundStart || !foundEnd {
		return nil, fmt.Errorf("%w: %s", errNoMarkers, readmeFile)
	}

	names, err := m.appNames(ctx)
	if err != nil {
		return nil, err
	}
	var table strings.Builder
	table.WriteString("\n\n| Image | Pull |\n| --- | --- |\n")
	for _, name := range names {
		fmt.Fprintf(&table, "| [%s](%s/%s) | `docker pull %s%s:rolling` |\n", name, packagesURL, name, ownRegistry, name)
	}
	table.WriteString("\n")

	return m.Source.
		WithNewFile(readmeFile, before+tableStart+table.String()+tableEnd+after).
		Changes(m.Source), nil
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
