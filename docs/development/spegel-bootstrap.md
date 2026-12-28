# Spegel Bootstrap Server

The `gardener-extension-spegel-bootstrap` command runs in the Shoot control plane on the Seed. It lists Shoot Nodes through the Shoot API server and provides bootstrap addresses for the Spegel processes running on the nodes.

## Endpoints

- `GET /bootstrap-nodes` is available on the mTLS listener. Clients must present a certificate signed by a CA in the configured client CA bundle.
- `GET /health` is available on a separate plaintext listener and returns `{"status":"ok"}`. It checks the HTTP server's health without querying the Shoot API server.

Peer discovery returns a JSON array matching the libp2p `peer.AddrInfo` format:

```json
[
  {
    "ID": "",
    "Addrs": ["/ip4/10.0.0.1", "/ip6/fd00::1"]
  }
]
```

Each entry represents one node and includes all its usable internal IPv4 and IPv6 addresses. Ready, non-terminating nodes are preferred, followed by other non-terminating nodes, then terminating nodes. Nodes are sorted by name within each group before applying the limit. The fallback allows initial cluster bootstrap while nodes are not yet Ready. Addresses are normalized, sorted, and deduplicated. Invalid addresses, scoped addresses, unspecified addresses, loopback addresses, multicast addresses, and link-local addresses are skipped. Nodes without usable addresses do not count toward the limit.

The peer ID is empty because the Kubernetes Node does not expose Spegel's libp2p identity. Spegel resolves the actual ID during connection establishment. The multiaddrs contain only the IP address; Spegel supplies its own transport and configured router port.

The default limit is three nodes. Spegel v0.8.3 consumes at most the first three entries, so increasing the server limit does not increase the number used by that client version. Grouping both address families in each entry preserves dual-stack addresses within this client limit.

If listing Nodes fails or no usable internal addresses are available, the endpoint returns HTTP 500. The entire node-list call has a 10-second timeout, including client-side throttling and the Shoot API request. An earlier HTTP request deadline or cancellation is also respected.

## Configuration

| Flag | Default |
| --- | --- |
| `--peers-bind-address` | `:443` |
| `--health-bind-address` | `:8080` |
| `--limit` | `3` |
| `--tls-cert-file` | `/var/run/secrets/certs/tls.crt` |
| `--tls-key-file` | `/var/run/secrets/certs/tls.key` |
| `--client-ca-file` | `/var/run/secrets/certs/bundle.crt` |
| `--shoot-api-server` | `https://kube-apiserver:443` |
| `--shoot-token-file` | `/var/run/secrets/cluster-access/token` |
| `--shoot-ca-file` | `/var/run/secrets/cluster-access/bundle.crt` |

The Shoot access credentials must permit listing Nodes. Missing or unreadable credential files, empty tokens, and invalid or empty Shoot CA bundles fail startup. The Shoot bearer token and CA file use client-go's rotation support. The server certificate and client CA bundle are loaded at startup; restart the command when these certificates change. TLS 1.2 is the minimum supported TLS version.

Both listeners are bound before serving requests. Startup errors are returned to the command, and either a serving failure or SIGINT/SIGTERM shuts down both servers. Shutdown allows up to 15 seconds for active requests before closing remaining connections.

## Bootstrap image

The Dockerfile target `registry-cache-spegel-peers` packages `/gardener-extension-spegel-bootstrap` in the shared distroless nonroot base. `make install` builds the command, and `make docker-images` includes its image alongside the extension and admission images. The OCI build workflow publishes `gardener/extensions/registry-cache-spegel-peers` for `linux/amd64` and `linux/arm64` to the registry selected by the snapshot or release workflow.

To build both architectures locally without publishing:

```sh
docker buildx build --platform linux/amd64,linux/arm64 \
  --target registry-cache-spegel-peers \
  --build-arg EFFECTIVE_VERSION=local \
  --tag registry-cache-spegel-peers:local \
  --output type=oci,dest=/tmp/spegel-bootstrap.oci.tar .
```

Skaffold builds `local-skaffold/gardener-extension-spegel-bootstrap`. The local Extension manifest sets this reference as the `spegel-peers` image-vector override, and Skaffold replaces it with the built image reference. The extension Helm chart passes the override through its existing ConfigMap and `IMAGEVECTOR_OVERWRITE` environment variable. The remote profile inherits this wiring. `hack/check-skaffold-deps.sh` checks the bootstrap command's build dependencies alongside the other commands.

## Node image compatibility and mirroring

[Spegel v0.8.3](https://github.com/spegel-org/spegel/releases/tag/v0.8.3) supports the bootstrap contract through `registry --bootstrap-kind=http --http-bootstrap-url=<https-url> --http-bootstrap-cert-dir=<directory>`. The certificate directory must contain `ca.crt`, `tls.crt`, and `tls.key` for mTLS. The CA bundle must therefore be mounted as `ca.crt` for the node client. The binary and image entrypoint are `/spegel`; subsequent node integration must use this path.

The HTTP bootstrap client accepts empty peer IDs and both IPv4 and IPv6 address-only multiaddrs. The default router address `:5001` listens on both address families; `[::]:5001` selects IPv6 only. Compatibility was checked with upstream bootstrap, listener, and shared IPv6 subnet tests, plus an mTLS request over IPv6 returning a dual-stack peer. Both image architectures were smoke-tested by running `/spegel registry --help`.

The upstream image is `ghcr.io/spegel-org/spegel:v0.8.3` with index digest `sha256:c89c82cf699e160fb027d83e00e81547b77cbf083d0f8877a6992ecad49da6f4`. The mirror at `europe-docker.pkg.dev/gardener-project/releases/3rd/spegel-org/spegel` has the same digest, which is pinned in `imagevector/images.yaml`. Its index contains `linux/amd64`, `linux/arm64`, and `linux/arm/v7` images and their attestation manifests.

Mirroring is managed through [ci-infra's image configuration](https://github.com/gardener/ci-infra/blob/master/config/images/images.yaml). [PR #8181](https://github.com/gardener/ci-infra/pull/8181) added the following entry:

```yaml
- source: ghcr.io/spegel-org/spegel
  destination: europe-docker.pkg.dev/gardener-project/releases/3rd/spegel-org/spegel
  tags:
  - v0.8.3
```

Spegel v0.8.3 fixes validation of the containerd registry configuration path. On containerd 2.4 or later, the path passed to `--containerd-registry-config-path` must appear in containerd's registry `config_path` list. The bootstrap protocol and CLI flags are unchanged from v0.8.2.

For later Spegel updates, check the upstream release for bootstrap/mTLS support, IPv6 behavior, and the binary path, then add its tag to the ci-infra mirror configuration. After the mirroring job completes, compare `crane digest` and `crane manifest` output for the upstream and mirrored images. Verify that the complete index retains at least `linux/amd64` and `linux/arm64`, including the associated attestations, before updating the tag, index digest, and `resourceId.version` in `imagevector/images.yaml`.

## Bootstrap release integration

The bootstrapper is built and versioned with the extension and admission images. The OCI workflow publishes it as the local OCM resource `gardener-extension-registry-cache-spegel-peers`, including CVE categorisation for the protected mTLS endpoint. Its `spegel-peers` entry in `imagevector/images.yaml` declares the release repository and maps `resourceId.name` to this OCM resource, leaving the tag unset. No bootstrapper digest is committed and no follow-up pinning PR is required.

The deployment integration in [#653](https://github.com/gardener/gardener-extension-registry-cache/issues/653) must resolve `spegel-peers` with `FindImage` and call `image.WithOptionalTag(version.Get().GitVersion)` before using `image.String()`, following Gardener's pattern for its own components. The version comes from `k8s.io/component-base/version`, which the extension build populates with the same effective version used to tag its images. An explicit tag or full image reference remains unchanged; a repository-only override receives the extension version as its tag.

The existing `imageVectorOverwrite` chart value and `IMAGEVECTOR_OVERWRITE` environment variable provide image overrides. Skaffold supplies the full reference of its locally built bootstrap image. Snapshot builds publish to `europe-docker.pkg.dev/gardener-project/snapshots/gardener/extensions/registry-cache-spegel-peers` and require an override pointing to that repository; defaulting the tag does not switch registries. The third-party Spegel node image remains pinned independently to its verified mirrored digest.

## Verification

The Ginkgo suites cover bootstrap behavior, mTLS, server lifecycle, image resolution on amd64 and arm64, bootstrap version defaults, explicit tags and image-reference overrides, snapshot repository overrides, and repository-only overrides that preserve the pinned Spegel digest. The Makefile includes `imagevector` in lint, formatting, unit-test, and coverage targets so these checks run in CI. Run the focused suites with `go test -race ./cmd/gardener-extension-spegel-bootstrap/... ./imagevector/...`, and run `make verify-extended` for generation checks, lint, formatting, coverage, and static security analysis.
