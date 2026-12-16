# Enterprise Web integration

The enterprise build uses `Dockerfile-jumpwaf`. BuildKit receives the pinned gateway and console plus the matching `web-ee` build stage. The installer ships only `jumpwaf:<version>-ee`. The image records the gateway Git revision in `org.jumpserver.gateway.revision`. CE and older releases continue to build their own Web images. Recover a failed upgrade with the previous release and its matching data and configuration.

## Request path

- JumpWAF listens on ports 80 and 443 inside the Web container, serves frontend files and proxies API and WebSocket traffic. The installer retains the published addresses. Public SSH/SFTP, browser proxy, RDP, database gateway and VNC connections enter through Web. Internal services and local database mappings keep their original paths.
- The Go entrypoint prepares the installer template, then starts the daemon and a loopback-only adapter. The adapter handles Core-authorized private downloads and the JDMC HTTPS upstream. Core decides whether to issue an internal file redirect. An external request for `/private-media/` gets a 404.
- The consolidated layout targets Kael at `koko:8083`. The standalone Chen and Kael containers are not required. The management service uses its own callback certificate, independent of website certificate changes.
- The `nginx` command in this image accepts the JDMC certificate check and reload operations. It does not start Nginx or parse user Nginx directives.
- An explicit `JUMPWAF_SSO_ORIGIN` enables the console under `/jumpwaf/`. Its ticket issuer socket is shared with enterprise Core. Core never mounts the daemon control socket. The console has no published management port. Launch the separate password console via the installer on loopback.

## Enterprise console access

Deploy the gateway binary, the adapter and the enterprise Core plug-in together. The console uses the same HTTPS origin as the main application. Core checks `rbac.view_jdmc` when issuing a one-time ticket. This grants full gateway administration, including write access. Only assign this permission to trusted operators.

The console rechecks the original Core login and permission on ticket exchange and every authenticated API read or write. The adapter sends only the required session information to a fixed Core endpoint over the internal network. A logout, lock or revoked permission invalidates access on the next request. A timeout or an unexpected response prevents the operation with a 503. The public proxy and the local recovery console do not depend on this check. Keep `/v1/session` on the private loopback listener.

## TCP and UDP

The installer uses a single plan for Compose port mappings and `JUMPWAF_STREAMS`. Each listener has a protocol, a container bind address, a published host address and a list of upstreams. TCP and UDP may share a port number. Additional listeners are opt-in. Use the installer settings for port changes and the console for access controls and balancing. A startup check compares the active sockets with the published plan.

The consolidated KoKo and Razor receivers trust a dedicated sender address for PROXY v1. Clients send the native protocol by default. When an external load balancer supplies PROXY v1 or v2, select only the corresponding listeners and configure the exact trusted sender CIDRs. UDP relays datagrams without a PROXY header. The older TCP-only environment variable remains supported for earlier installers.

## Upgrade contract

The installer invokes `check-migration` against an isolated copy before switching. The active `gateway.toml` and the generated `.installer-defaults` baseline are distinct. If only the installer template changed, regenerate it and preserve the local console settings. If an operator edited the active policy and the template also changed, stop and review the generated candidate. Restore a missing active policy from backup. Conflicting edits to managed sockets or pre-existing pilot listeners require review before handover.

## Checks

Run these commands in this directory with Go 1.24 or later. Set `JUMPWAF_TEST_BINARY` to the absolute path of the matching gateway binary to exercise the console handoff and daemon integration as well.

```sh
go vet -mod=readonly ./...
go test -mod=readonly -race -count=1 ./...
```
