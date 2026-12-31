# JumpServer Web

**English** | [中文](./README_ZH.md)

JumpServer Web gives administrators and users one address for the JumpServer management console, web terminal, and client downloads. The `jumpserver/web` image bundles the Lina and Luna frontends and routes API and session traffic to JumpServer. Deploy it alongside those services to give users a single HTTP or HTTPS entry point. [JumpServer](https://github.com/jumpserver/jumpserver)

## FAQ

### Which image should I choose?

| If you need… | Choose |
| --- | --- |
| The management console and web terminal | **CE**, built from [`Dockerfile`](./Dockerfile) |
| The same features plus locally hosted session playback, desktop client installers, WebLite, and applet dependencies | **EE**, built from [`Dockerfile-ee`](./Dockerfile-ee) |

### Which gateway serves the enterprise portal?

CE uses native NGINX. [Dockerfile-ee](./Dockerfile-ee) extends the matching CE image with the enterprise assets, JumpGate, its console and the `jms-gateway-adapter` binary. The single `web:<version>-ee` image runs one engine at a time. The default command is `jumpgate`. The `nginx` command invokes the CE entrypoint and native NGINX.

In the EE installer, set `WEB_GATEWAY=nginx` or `WEB_GATEWAY=jumpgate` in `config.txt`, then run `./jmsctl.sh gateway apply`. Switching recreates Web and interrupts existing connections. NGINX does not enforce JumpGate policies. See [the integration notes](./gateway-adapter/README.md).

The EE image builds the adapter from `gateway-adapter/`. For older JDMC releases and upgrade scripts, `jumpgate-jms` and `jumpwaf-jms` both link to `jms-gateway-adapter`.

### How do users get a client in private-only mode?

The EE image includes an offline connection guide under `/opt/private-access`. The matching installer serves it on the public authentication listener only in private-only mode. Ordinary and pilot deployments keep their existing home page and downloads.

On a user click the guide opens `jms2://open?site=https%3A%2F%2Fgateway.example.org` with the current HTTPS origin, including any non-default port. Paths, queries, fragments and credentials are never forwarded. Users confirm the prefilled address in the client. Active sessions and pending logins only regain focus. Browsers cannot reliably detect an installed handler, so the guide offers downloads after 2.4 seconds in the foreground. Users can also open downloads directly if a prompt was dismissed, the scheme was blocked or the client is outdated. The manifest loads on demand and a download requires an explicit click.

Pin a client with verified enrollment, helper installation and renewal in `client-version.txt`. Set the space-separated `PRIVATE_ACCESS_CLIENTS` build argument in `Dockerfile-ee` to the tested platforms, such as `macos-arm64`. The bundled 5.3.0 client predates enrollment, so the list defaults to empty and the page directs users to their administrator.

`private-access/build.sh` hard-links the selected installers from `client.sh` in the same layer and records platform, filename, size and SHA-256. Keep the general tools directory private. Site-specific preview packages must exclude credentials, VPN private keys and TLS private keys.

### What can users access, including in offline deployments?

| Path | What users get |
| --- | --- |
| `/` or `/ui/` | The Lina management console |
| `/luna/` | The Luna web terminal and connection workspace |
| `/static/pam/<version>/` | PAM Agent binaries and `SHA256SUMS` from Core's shared static directory. Use the download links in the application access wizard. |
| `/download/public/` | JumpServer Desktop Client installers for Windows x64 and macOS Apple silicon in EE |
| `/download/applets/` | The WebLite x64 MSI and offline applet packages such as Tinker and DBX in EE |
| `/player/` | The session recording player in EE |

For offline deployments, mount Core's static directory at `/opt/jumpserver/data/static` in the Web container for PAM Agent downloads. For other downloads, verify that the Web image contains the files your users need. When a file is missing under `/download/`, [Nginx](./includes/common.conf) redirects the browser to the same path on `static.jumpserver.org`.

### What should I check after deployment?

Replace the example address with your deployed Web URL, including its scheme and port.

```bash
JMS_URL=https://jumpserver.example.com
curl -fsS "$JMS_URL/web/health/"
# Expected response: {"status": "ok"}
```

The health endpoint checks that the Web container can respond. To verify the full path, sign in at `/ui/` and open a web terminal from `/luna/`. If either action fails, check that the enabled backend services are running and their upstream names resolve from the Web container. Koko serves the Chen database workbench at `/koko/chen/` and Kael at `/kael/`. See [`includes/`](./includes/).

### How do I configure HTTPS, a reverse proxy, or backend routes?

These settings apply when the container starts with the bundled Nginx templates. See [`init.sh`](./init.sh).

| I want to… | Set |
| --- | --- |
| Serve HTTPS for my domain | Set `SERVER_NAME` and mount your certificate and key under `/etc/nginx/cert/`. The default filenames are `server.crt` and `server.key`. Set `SSL_CERTIFICATE` and `SSL_CERTIFICATE_KEY` for custom filenames. Map the host port to container port `443`. |
| Redirect HTTP to HTTPS | Set `HTTPS_PORT` to the externally published HTTPS port, such as `443` or `8443`. The container listens on `80` and `443`. |
| Forward the client address through a trusted upstream proxy | Set `USE_LB=0` when the upstream proxy manages `X-Forwarded-For`. The default `USE_LB=1` sets the forwarded address to the direct peer address. |
| Enable IPv6, adjust the request body limit, or disable compression | Use `USE_IPV6=1`, `CLIENT_MAX_BODY_SIZE`, or `GZIP=off`. |
| Disable a backend route or enable enterprise routes | Set `CORE_ENABLED=0` to disable Core routes. `KOKO_ENABLED=0` disables Koko and Kael routes. `KAEL_ENABLED=0` disables only Kael. `USE_XPACK=1` enables JDMC and also enables Razor unless `RAZOR_ENABLED=0`. |

When Helm mounts `/etc/nginx/sites-enabled/jms.conf`, the startup script uses that file as the site configuration. Manage TLS and component routes through the chart's configuration.

### How do I enable TLCP in Enterprise Edition?

The default enterprise build includes the pinned JumpGate TLCP release.
The standard Web target and NGINX continue to use their existing system libraries.
The installer provisions the ordinary HTTPS identity first. JDMC can then upload
the signing and encryption pairs together. Its existing `nginx -t` and
`nginx -s reload` control commands validate the staged files as the gateway user
and atomically publish a new identity. An incompatible candidate leaves the
running identity unchanged. Run `docker exec jms_web jms-gateway-adapter tlcp-status`
to distinguish a ready listener, a JDMC-managed identity and a gateway-managed
identity. The command is unavailable when the active engine is NGINX.

### How do I build an image from this checkout?

Run Docker Buildx Bake from the repository root. It builds Lina and Luna as dependencies and loads the selected Web image into Docker by default. The EE target also builds CE and pulls the `jumpserver/web-static` image pinned in `Dockerfile-ee`. See [`docker-bake.hcl`](./docker-bake.hcl).

```bash
VERSION=dev docker buildx bake       # jumpserver/web:dev-ce
VERSION=dev docker buildx bake ee
```

The EE builder needs pull access to `registry.fit2cloud.com/jumpserver/jumpgate`. Update the image tag, multi-platform digest and Git revision in `Dockerfile-ee` together after an independent JumpGate release. BuildKit selects the target architecture. Web verifies both values and copies only the executable, console, private TLS libraries and licenses. CE has no JumpGate dependency.

Set `LINA_BRANCH` and `LUNA_BRANCH` to select frontend branches. Set `PUSH_ENABLED=true` to push the selected Web image to the registry.

If your builder can already resolve `jumpserver/lina:${VERSION}` and `jumpserver/luna:${VERSION}`, you can build CE directly.

```bash
VERSION=dev
docker buildx build --build-arg VERSION="${VERSION}" \
  -t "jumpserver/web:${VERSION}-ce" --load .
```

### Hygon VM compatibility

Some Hygon VMs report a one-byte L1 data cache line, which [prevents NGINX from building the SSI hash](https://github.com/nginx/nginx/issues/1555). AMD64 images load `ngx_cacheline_module.so` to restore the compile-time default only when NGINX detects this value. Other architectures skip the module entirely. If you mount a custom `nginx.conf`, preserve the image's `load_module` line.

When updating the NGINX base image, verify the matching upstream source archive and update [SHA256SUMS](./nginx-cacheline/SHA256SUMS). The module must match the NGINX version.

### Which image do I rebuild to update an installer or the session player?

| Asset | Version file and downloader | Rebuild |
| --- | --- | --- |
| Desktop Client or WebLite | [`client-version.txt`](./client-version.txt) · [`client.sh`](./client.sh). `CLIENT_VERSION` and `WEBLITE_VERSION` pin separate Luna releases. The Desktop Client keeps the `Client_<ver>_*` compatibility symlinks. | EE only |
| Session player, Tinker, DBX, OpenSSH, or `mongosh` | [`versions.txt`](./versions.txt) · [`static.sh`](./static.sh). Update the corresponding JumpServer references listed in `versions.txt` when changing versions. | `web-static`, then EE with the new base image tag |

Build a local copy of the offline asset image with `Dockerfile-static`.

```bash
docker buildx build -f Dockerfile-static -t jumpserver/web-static:dev --load .
```

## License

Copyright (c) 2014-2026 FIT2CLOUD, All rights reserved.

Licensed under the GNU General Public License version 3 (GPLv3), consistent with the [JumpServer main repository](https://github.com/jumpserver/jumpserver). See [LICENSE](LICENSE) for the full license text.
