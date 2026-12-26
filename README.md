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

## Mirrors

The `mirror` workflow copies upstream images to `ghcr.io/macropower/mirror`, for
pipelines that reach the pull rate limits of the upstream registries. To use a
mirror, replace the registry prefix and keep the name, the tag, and the digest:

```diff
-public.ecr.aws/docker/library/debian:13-slim
+ghcr.io/macropower/mirror/debian:13-slim
```

Each mirror has the same digest and the same platforms as the upstream image, so
an existing digest pin remains valid. The upstream project builds the image, so
a mirror does not carry a signature or an attestation of this repository.

To mirror another image, add it to `mirror/images.go`. GHCR might create the
package of a new image as private, so check the visibility in its package
settings after the first copy.

The modules of this repository use the mirrors too, and they must pin the digest.
The `mirror` module and the `image` toolchain must not use a mirror, because they
have to work when the mirrors are missing. The `lint-circular` check enforces
both rules.

To move an app to a new tag, such as a new Python minor, first add the tag to
`mirror/images.go`. Renovate proposes the tag for the app after the `mirror`
workflow has copied it.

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
| `mirror` | The list of upstream images to copy, and the module that copies them |
| `ci` | The checks that cover the whole repository, and the vulnerability scan |

The modules import toolchains from [MacroPower/x](https://github.com/MacroPower/x),
and `dagger.lock` pins their commit. The `image` toolchain tags, labels, pushes,
signs, and copies images. The `ci` module uses the `security` and `zizmor`
toolchains.

Projects in `MacroPower/x` can use the images of this repository. A pipeline that
depends on its own images cannot replace a broken one, so the modules here must
not use an image that this repository builds. The `lint-circular` check enforces
that rule for this repository and for the imported toolchains.

## Adding an image

1. Create the module, and give it access to the `image` toolchain:

   ```sh
   dagger module init go --name my-app --path apps/my-app --install -y
   cd apps/my-app
   dagger module client add github.com/MacroPower/x/toolchains/image@main --sdk=go -y
   ```

2. Copy `apps/ldap-debug/main.go` to `apps/my-app/main.go`. Change the package
   name, the type name, the constants, `Build`, and `testPlatform`.
3. Add a `// renovate:` comment on the line before each pinned version, so that
   Renovate updates it.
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
