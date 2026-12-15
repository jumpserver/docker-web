# Enterprise Web integration

The enterprise build uses `Dockerfile-jumpwaf`. The existing CE and EE Web Dockerfiles remain independent. BuildKit receives two named image contexts from CI, a gateway with its matching console and the same release of `jumpserver/web:<version>-ee`. The output is `jumpwaf:<version>-ee`. The build carries the gateway Git revision in the `org.jumpserver.gateway.revision` image label. Keep both EE images in the offline package.

## Request path

- JumpWAF listens on ports 80 and 443 inside the Web container, serves frontend files and proxies API and WebSocket traffic. The installer retains the published addresses. The SSH, database, VNC and RDP services keep their own port mappings.
- The Go entrypoint prepares the installer template, then starts the daemon and a loopback-only adapter. The adapter handles Core-authorized private downloads and the JDMC HTTPS upstream. Core decides whether to issue an internal file redirect. An external request for `/private-media/` gets a 404.
- The consolidated layout targets Kael at `koko:8083`. The standalone Chen and Kael containers are not required. The management service uses its own callback certificate, independent of website certificate changes.
- The `nginx` command in this image accepts the JDMC certificate check and reload operations. It does not start Nginx or parse user Nginx directives.
- An explicit `JUMPWAF_SSO_ORIGIN` enables the console under `/jumpwaf/`. Its ticket issuer socket is shared with enterprise Core. Core never mounts the daemon control socket. The console has no published management port. Launch the separate password console via the installer on loopback.

## Enterprise console access

Deploy the gateway binary, the adapter and the enterprise Core plug-in together. The console uses the same HTTPS origin as the main application. Core checks `rbac.view_jdmc` when issuing a one-time ticket. This grants full gateway administration, including write access. Only assign this permission to trusted operators.

The console rechecks the original Core login and permission on ticket exchange and every authenticated API read or write. The adapter sends only the required session information to a fixed Core endpoint over the internal network. A logout, lock or revoked permission invalidates access on the next request. A timeout or an unexpected response prevents the operation with a 503. The public proxy and the local recovery console do not depend on this check. Keep `/v1/session` on the private loopback listener.

## Upgrade contract

The installer invokes `check-migration` against an isolated copy before switching. The active `gateway.toml` and the generated `.installer-defaults` baseline are distinct. If only the installer template changed, regenerate it and preserve the local console settings. If an operator edited the active policy and the template also changed, stop and review the generated candidate. Restore a missing active policy from backup. A site that already publishes TCP services through a previous gateway needs an explicit port handover.

## Checks

Run these commands in this directory with Go 1.24 or later. Set `JUMPWAF_TEST_BINARY` to the absolute path of the matching gateway binary to exercise the console handoff and daemon integration as well.

```sh
go vet -mod=readonly ./...
go test -mod=readonly -race -count=1 ./...
```
