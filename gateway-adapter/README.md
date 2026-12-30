# JumpServer gateway adapter

The EE image builds `jms-gateway-adapter` from `gateway-adapter/` and installs it in `/usr/local/bin`. Both `jumpgate-jms` and `jumpwaf-jms` remain available as symlinks to this executable so existing JDMC releases and upgrade scripts can keep using the old commands. When administering older Web images, use the command shipped with that image. The gateway command, configuration paths and environment variables are unchanged.

Build `Dockerfile-ee` with the matching `jumpserver/web:<version>-ce` parent and pull access to the enterprise registry. The Dockerfile selects the multi-platform JumpGate image and verifies the embedded tag and Git revision. CI records its Git revision in `org.jumpserver.gateway.revision`. The EE package ships only `web:<version>-ee`. The asset layers, native NGINX and CE initialization are inherited. The private build contributes its daemon, console and license. The adapter runs only in JumpGate mode.

The installer selects the command and the matching health check, mounts and port plan from `WEB_GATEWAY` in `config.txt`. Use `nginx` or `jumpgate` and run `./jmsctl.sh gateway apply`. Both share the external TCP and UDP mappings. Drain sessions before changing engines. Switching to NGINX disables JumpGate policies and console sign-in. A failed JumpGate start never triggers an automatic downgrade. Recover a failed release upgrade with the previous release and its matching data and configuration.

## Request path

- JumpGate listens on ports 80 and 443 inside the Web container, serves frontend files and proxies API and WebSocket traffic. The installer retains the published addresses. Public SSH/SFTP, browser proxy, RDP, database gateway and VNC connections enter through Web. Internal services and local database mappings keep their original paths.
- The Go entrypoint prepares the installer template, then starts the daemon and a loopback-only adapter. The adapter handles Core-authorized private downloads and the JDMC HTTPS upstream. Core decides whether to issue an internal file redirect. An external request for `/private-media/` gets a 404.
- The consolidated layout targets Kael at `koko:8083`. The standalone Chen and Kael containers are not required. The management service uses its own callback certificate, independent of website certificate changes.
- JDMC invokes `nginx -t` and `nginx -s reload`. In JumpGate mode the adapter handles these operations. In NGINX mode they reach `/usr/sbin/nginx`.
- An explicit `JUMPGATE_SSO_ORIGIN` enables the console under `/jumpgate/`. Its ticket issuer socket is shared with enterprise Core. Core never mounts the daemon control socket. The console has no published management port. Launch the separate password console via the installer on loopback.

## Site certificate renewal

The site mount can be a stable ACME directory. Both configured files may be relative symlinks within that mount. JumpGate opens the pair again on every JDMC validation and reload. Absolute targets, links that leave the mount, broken links and non-regular files are rejected. Each source file is limited to 256 KiB.

Replace both files inside the mounted directory, then run `docker exec jms_web nginx -t && docker exec jms_web nginx -s reload`. The same hook works after switching engines. Changing the target of the directory mount itself requires recreating the container.

## Enterprise console access

Deploy the gateway binary, the adapter and the enterprise Core plug-in together. The console uses the same HTTPS origin as the main application. Core checks `rbac.view_jdmc` when issuing a one-time ticket. This grants full gateway administration, including write access. Only assign this permission to trusted operators.

The console rechecks the original Core login and permission on ticket exchange and every authenticated API read or write. The adapter sends only the required session information to a fixed Core endpoint over the internal network. A logout, lock or revoked permission invalidates access on the next request. A timeout or an unexpected response prevents the operation with a 503. The public proxy and the local recovery console do not depend on this check. Keep `/v1/session` on the private loopback listener.

## TCP and UDP

The installer uses a single plan for Compose port mappings and `JUMPGATE_STREAMS`. Each listener has a protocol, a container bind address, a published host address and a list of upstreams. TCP and UDP may share a port number. Additional listeners are opt-in. Use the installer settings for port changes and the console for access controls and balancing. A startup check compares the active sockets with the published plan.

The consolidated KoKo and Razor receivers trust a dedicated sender address for PROXY v1. Clients send the native protocol by default. When an external load balancer supplies PROXY v1 or v2, select only the corresponding listeners and configure the exact trusted sender CIDRs. UDP relays datagrams without a PROXY header. The older TCP-only environment variable remains supported for earlier installers.

## Upstream health checks

EE Web reads the capability marker `/usr/share/jumpgate/active-health-v1` copied from the pinned gateway image. Older tagged images keep their original template. When the marker is present, enabled HTTP pools check each resolved endpoint every 10 seconds with a 3 second deadline. Three consecutive failures remove an endpoint from rotation and two consecutive successes restore it. A pool with no available endpoint returns 503.

| Pool | Check |
| --- | --- |
| Core | GET `/api/health/`, 2xx and a top-level JSON boolean `status = true` |
| KoKo, Kael | GET `/koko/health/`, GET `/kael/health/ready` |
| Razor, NEC | GET `/razor/health/`, GET `/nec/health/` |
| Standalone Chen | GET `/ready` |
| Local adapter | GET `/healthz` checks the adapter process only |
| SSO console | TCP connection to the loopback listener |

No probes log in, open asset sessions, or change TCP/UDP listeners. Review HTTP checks in the upstream editor and use endpoint details on the topology for diagnosis.

When only the health defaults change, the migration adds missing checks on matching managed addresses, keeping operator edits, custom probes and changed endpoints intact. Unrecognized baselines still require review. Once the defaults have migrated, explicitly disabled checks stay disabled.

## Optional WAF policy files

With a fragment-aware JumpGate image and matching installer, put `includes = ["waf.d/core.toml"]` at the top of `/etc/jumpgate/config/gateway.toml` and create the following file next to it under `waf.d/core.toml`. Keep the directory and files writable by the gateway service account (UID 65534). Leave `.installer-defaults` untouched.

```toml
[[route_security.core-api.waf_rules]]
id = "deny-example"
action = "block"
conditions = [{field="path", op="equals", value="/api/example-private"}]
```

This applies only to `core-api`. More specific session and ticket routes have separate IDs. Check and reload the entry point once after changing the file layout. Publishing from the console or CLI now updates the declaring files, including after rollback. The installer snapshots the selected files for preflight and recovery. Single-file installations continue to use their original file. Starting from a flattened `check --print` export also uses single-file mode.

## Upgrade contract

The installer invokes `check-migration` against an isolated copy before switching. The active `gateway.toml` and the generated `.installer-defaults` baseline are distinct. If only the installer template changed, regenerate it and preserve the local console settings. If an operator edited the active policy and the template also changed, stop and review the generated candidate. Restore a missing active policy from backup. Conflicting edits to managed sockets or pre-existing pilot listeners require review before handover.

## Checks

After building a platform image, run `bash tests/test_dual_engines.sh jumpserver/web:<version>-ee` from the repository root. It starts both commands in isolated containers and tests NGINX with both JumpGate executables unavailable.

Run these commands in this directory with Go 1.24 or later. Set `JUMPGATE_TEST_BINARY` to the absolute path of the matching gateway binary to exercise the console handoff and daemon integration as well.

```sh
go vet -mod=readonly ./...
go test -mod=readonly -race -count=1 ./...
```

## Upgrading an existing gateway

The JumpGate image accepts legacy `JUMPWAF_*` environment variables if their
`JUMPGATE_*` equivalents are absent. Existing paths for TLS, logs, the control
socket and the issuer stay available. The gateway only migrates the original
installer-owned console prefix when the old baseline matches. An unrelated
change still stops migration for operator review. Old console POSTs use a
same-origin HTTP 307. Both mounts return 404 with SSO disabled. The internal
session verifier keeps the previous GET path and binding header so that the
previous and current Core releases enforce the same permission.
