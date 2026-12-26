package mirror

// images lists the upstream images to mirror. Each entry pins a digest, and
// Renovate updates it when upstream moves the tag. The mirror keeps the last
// path segment and the tag, such as "debian:13-slim".
var images = []string{
	// The tests of the security toolchain in MacroPower/x scan this image, because
	// it has known vulnerabilities.
	// renovate: datasource=docker depName=public.ecr.aws/docker/library/alpine
	"public.ecr.aws/docker/library/alpine:3.10@sha256:451eee8bedcb2f029756dc3e9d73bab0e7943c1ac55cff3a4861c52a0fdd3e98",
	// renovate: datasource=docker depName=public.ecr.aws/docker/library/debian
	"public.ecr.aws/docker/library/debian:13-slim@sha256:faa19aad47c2bab02ff384beff2e98af8a452d6a089015a639b502e123d48979",
	// The 1.27 tag also holds Windows images of 5 GB, and a copy includes every
	// platform. The Linux images of both tags are the same.
	// renovate: datasource=docker depName=public.ecr.aws/docker/library/golang
	"public.ecr.aws/docker/library/golang:1.27-trixie@sha256:9e90ede802d84ae4c908cea5ebd9751386bd5c925d94e51c45b38844341e4e50",
	// renovate: datasource=docker depName=public.ecr.aws/docker/library/node
	"public.ecr.aws/docker/library/node:24-slim@sha256:57701ab7c5e907b8a28c043c4ae5dad66156fc2016bc05602f07d688cf2c0202",
	// renovate: datasource=docker depName=public.ecr.aws/docker/library/node
	"public.ecr.aws/docker/library/node:26-slim@sha256:a74d637856659a6f5bb7e8e815a0c9c0be1901711ae0d0279c1e8a53e8d0c27e",
	// renovate: datasource=docker depName=public.ecr.aws/docker/library/python
	"public.ecr.aws/docker/library/python:3.12-alpine@sha256:3ed2b2d6f92e4b4fce1ae0ea0e6759f05799626387ec288962e947565ab7d3dc",
	// renovate: datasource=docker depName=public.ecr.aws/docker/library/registry
	"public.ecr.aws/docker/library/registry:3@sha256:b16f50434f3fc0f545c4b340b166b0d80f229c027859729bff1407396d006586",
}
