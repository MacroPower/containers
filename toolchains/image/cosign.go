package image

import (
	"context"
	"encoding/base64"
	"encoding/json"
	"fmt"

	"dagger.io/dagger/core"
	"golang.org/x/sync/errgroup"
)

// renovate: datasource=docker depName=gcr.io/projectsigstore/cosign
const cosignImage = "gcr.io/projectsigstore/cosign:v3.1.7"

// signKeyless signs each digest with cosign keyless signing (Fulcio and
// Rekor). Cosign requests its own OIDC tokens through the request URL and the
// request token, so a token cannot expire before cosign uses it.
func signKeyless(
	ctx context.Context,
	digests []string,
	oidcRequestURL string,
	oidcRequestToken *core.Secret,
	registryHost string,
	registryUsername string,
	registryPassword *core.Secret,
) error {
	ctr, err := withRegistryConfig(ctx, core.NewContainer().From(cosignImage), registryHost, registryUsername, registryPassword)
	if err != nil {
		return err
	}
	ctr = ctr.
		WithEnvVariable("ACTIONS_ID_TOKEN_REQUEST_URL", oidcRequestURL).
		WithSecretVariable("ACTIONS_ID_TOKEN_REQUEST_TOKEN", oidcRequestToken)

	g, gCtx := errgroup.WithContext(ctx)
	for _, digest := range digests {
		g.Go(func() error {
			_, err := ctr.WithExec([]string{"cosign", "sign", digest, "--yes"}).Sync(gCtx)
			if err != nil {
				return fmt.Errorf("sign %s: %w", digest, err)
			}
			return nil
		})
	}
	return g.Wait()
}

// withRegistryConfig mounts the registry credentials for tools such as cosign
// and crane. They use their own registry clients, which do not read the
// registry credentials of Dagger. The container is unchanged when password is
// nil.
//
// The function builds the file without a helper container. Otherwise, the
// mirror module needs a mirrored image before it can push one.
func withRegistryConfig(ctx context.Context, ctr *core.Container, host, username string, password *core.Secret) (*core.Container, error) {
	if password == nil {
		return ctr, nil
	}
	plaintext, err := password.Plaintext(ctx)
	if err != nil {
		return nil, fmt.Errorf("read registry password: %w", err)
	}
	config, err := json.Marshal(map[string]any{
		"auths": map[string]any{
			host: map[string]string{
				"auth": base64.StdEncoding.EncodeToString([]byte(username + ":" + plaintext)),
			},
		},
	})
	if err != nil {
		return nil, fmt.Errorf("encode registry config: %w", err)
	}
	return ctr.
		WithMountedSecret("/tmp/docker/config.json", core.SetSecret("registry-config", string(config)),
			// The user of an image is not always root, so each user can read
			// the file.
			core.ContainerWithMountedSecretOpts{Owner: "0:0", Mode: 0o444}).
		WithEnvVariable("DOCKER_CONFIG", "/tmp/docker"), nil
}
