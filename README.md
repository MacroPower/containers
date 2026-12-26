# Containers

This repository builds and publishes container images. [Dagger](https://dagger.io)
modules written in Go define, test, and publish each image.

## Images

Each image supports `linux/amd64` and `linux/arm64`. Its tags are the version,
each shorter prefix of the version, and `rolling`. For example, version `2.6.10`
publishes the tags `2.6.10`, `2.6`, `2`, and `rolling`.

<!-- images:start -->

| Image | Pull |
| --- | --- |
| [kubernetes-python](https://github.com/MacroPower/containers/pkgs/container/kubernetes-python) | `docker pull ghcr.io/macropower/kubernetes-python:rolling` |
| [ldap-debug](https://github.com/MacroPower/containers/pkgs/container/ldap-debug) | `docker pull ghcr.io/macropower/ldap-debug:rolling` |

<!-- images:end -->

GitHub Actions signs each image with a build provenance attestation and with
cosign. To verify an image, run one of these commands:

```sh
gh attestation verify oci://ghcr.io/macropower/ldap-debug:rolling --repo MacroPower/containers

cosign verify ghcr.io/macropower/ldap-debug:rolling \
  --certificate-identity-regexp '^https://github.com/MacroPower/containers/' \
  --certificate-oidc-issuer https://token.actions.githubusercontent.com
```

## Development

[Devbox](https://www.jetify.com/devbox) installs the tools. Dagger also needs a
running container engine, such as Docker.

| Command | Result |
| --- | --- |
| `task check` | Runs every check that CI runs |
| `task generate` | Updates the generated code and the image table |
| `task format` | Formats the Go code |
| `dagger check ldap-debug:test` | Tests one image |
| `dagger call ldap-debug build terminal` | Opens a shell in one image |

Run `task generate` after each change to a module, and commit the result. The
generated code holds line numbers, so most edits change it.

## Layout

| Path | Content |
| --- | --- |
| `apps/<name>` | The module that builds, tests, and publishes one image |
| `toolchains/image` | The shared module that tags, labels, pushes, and signs images |
| `ci` | The checks that cover the whole repository, and the vulnerability scan |

The `ci` module imports the `security` and `zizmor` toolchains from
[MacroPower/x](https://github.com/MacroPower/x), and `dagger.lock` pins their
commit. Projects in that repository can use the images of this one. A pipeline
that depends on its own images cannot replace a broken one, so the modules here
must not use an image that this repository publishes. The `lint-circular` check
enforces that rule for this repository and for the imported toolchains.

## Adding an image

1. Create the module, and give it access to the shared module:

   ```sh
   dagger module init go --name my-app --path apps/my-app --install -y
   cd apps/my-app
   dagger module client add ../../toolchains/image --sdk=go -y
   ```

2. Copy `apps/ldap-debug/main.go` to `apps/my-app/main.go`. Change the package
   name, the type name, the constants, `Build`, and `testPlatform`.
3. Add a `// renovate:` comment to each pinned version, so that Renovate updates
   it.
4. Run `task generate` and `task check`.
5. After the merge, run the `release` workflow by hand with `force` selected. The
   first publish needs `force`, because GHCR denies a read of a package that does
   not exist.

## Releases

A push to `main` that changes a module runs the `release` workflow. The workflow
tests and publishes each image whose module changed. It compares a hash of the
module source with a label on the `rolling` image, and it skips the image when
they match. To publish without a change to the module, run the workflow by hand
with `force` selected.
