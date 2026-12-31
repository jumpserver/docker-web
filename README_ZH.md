# JumpServer Web

[English](./README.md) | **中文**

管理员和用户通过同一个地址就可以打开 JumpServer 管理后台、使用 Web 终端和下载客户端。`jumpserver/web` 镜像内置 Lina 和 Luna，并把 API 和会话流量转发给 JumpServer 后端。与后端服务一起部署，即可提供统一的 HTTP/HTTPS 入口。[JumpServer](https://github.com/jumpserver/jumpserver)

## 常见问题

### 我该选 CE 还是 EE？

| 需求 | 镜像 |
| --- | --- |
| 使用管理后台和 Web 终端 | **CE**，由 [`Dockerfile`](./Dockerfile) 构建 |
| 在上述功能之外，本地提供录像回放、桌面客户端、WebLite 和应用发布依赖 | **EE**，由 [`Dockerfile-ee`](./Dockerfile-ee) 构建 |

### 企业版由哪个网关提供 Web 服务？

社区版使用原生 NGINX。[Dockerfile-ee](./Dockerfile-ee) 基于同版本社区版，增加企业版资源、JumpGate、控制台和 JumpServer 适配器 `jms-gateway-adapter`。企业版只交付一个 `web:<版本>-ee` 镜像。默认启动命令 `jumpgate`，改用 `nginx` 时执行社区版初始化脚本并启动原生 NGINX。两个引擎不会同时运行。

在企业版 `config.txt` 里设置 `WEB_GATEWAY=nginx` 或 `WEB_GATEWAY=jumpgate`，执行 `./jmsctl.sh gateway apply` 生效。切换会重建 Web 并断开已有连接。NGINX 不执行 JumpGate 防护策略。详见[集成说明](./gateway-adapter/README.md)。

企业版镜像在构建时从 `gateway-adapter/` 编译适配器。为兼容旧版 JDMC 和升级脚本，`jumpgate-jms` 和 `jumpwaf-jms` 仍可调用，两个名称都指向 `jms-gateway-adapter`。

### 仅私网部署如何分发客户端？

企业版镜像把离线引导页和下载清单放在 `/opt/private-access`。只有配套安装器启用仅私网模式后，公网认证入口才会使用这组文件。普通站点和试点模式沿用原来的首页和下载目录。

点击「打开 JumpServer 客户端」后，引导页通过 `jms2://open?site=https%3A%2F%2Fgateway.example.org` 传入当前 HTTPS 站点地址（含非默认端口）。链接不携带路径、查询参数、片段或凭据。客户端预填登录页，用户确认地址后点击登录。已登录或正在认证时只唤起窗口。浏览器没有可靠的安装检测接口，如果页面仍处于前台，约 2.4 秒后展示下载选项。若浏览器拦截或用户取消，可点击「未安装或打不开？下载客户端」。仅在打开下载区时读取清单，用户确认后才下载。旧客户端不识别此入口时，请从下载区升级。

构建时，先在 `client-version.txt` 选定经过私网登录、网络助手和续租验证的正式客户端。再在 `Dockerfile-ee` 中设置 `PRIVATE_ACCESS_CLIENTS`，例如 `macos-arm64`，也可用空格分隔多个已验证的平台。当前随包的 5.3.0 不支持私网接入，默认清单为空，页面会提示联系管理员。

`private-access/build.sh` 只从 `client.sh` 已下载的文件中选择明确启用的安装包。同一层使用硬链接，清单包含平台、文件名、大小和 SHA-256。严禁把 `/opt/download` 整体映射到公网。站点专用的预览包只能用于对应的测试环境，不能包含用户凭据、VPN 私钥或 TLS 私钥。

### 用户能访问什么？离线时还能下载哪些文件？

| 路径 | 可访问的内容 |
| --- | --- |
| `/` 或 `/ui/` | Lina 管理后台 |
| `/luna/` | Luna Web 终端与连接工作台 |
| `/static/pam/<版本号>/` | Core 通过共享静态目录提供 PAM Agent 二进制文件和 `SHA256SUMS`。请使用应用接入向导中的下载链接。 |
| `/download/public/` | EE 提供 Windows x64 和 Apple 芯片 Mac 的 JumpServer 桌面客户端安装包 |
| `/download/applets/` | EE 提供 WebLite x64 MSI 以及 Tinker、DBX 等离线应用包 |
| `/player/` | EE 提供录像播放器 |

离线部署时，请将 Core 的静态目录挂载到 Web 容器的 `/opt/jumpserver/data/static`，供用户下载 PAM Agent。其他下载文件请确认已包含在 Web 镜像中。如果 `/download/` 下缺少文件，[Nginx](./includes/common.conf) 会将浏览器重定向到 `static.jumpserver.org` 上的同一路径。

### 部署后怎么确认能用？

将示例地址替换为实际部署的 Web 地址，带上协议和端口。

```bash
JMS_URL=https://jumpserver.example.com
curl -fsS "$JMS_URL/web/health/"
# 预期响应: {"status": "ok"}
```

健康检查用于确认 Web 容器能够响应。要验证完整访问链路，再到 `/ui/` 登录，从 `/luna/` 打开一个 Web 终端。如果登录或连接失败，检查已启用的后端是否运行，以及 Web 容器能否解析相应的上游地址。Chen 数据库工作台通过 `/koko/chen/` 访问，Kael 通过 `/kael/` 访问，两者都转发到 Koko。见 [`includes/`](./includes/)。

### 怎么配置 HTTPS、前置代理和后端路由？

以下设置适用于容器启动时使用内置 Nginx 模板的部署方式。见 [`init.sh`](./init.sh)。

| 需求 | 配置 |
| --- | --- |
| 用自己的域名提供 HTTPS | 设置 `SERVER_NAME`，把证书和私钥挂载到 `/etc/nginx/cert/`。默认文件名为 `server.crt` 和 `server.key`，可用 `SSL_CERTIFICATE` 和 `SSL_CERTIFICATE_KEY` 指定其他文件名。将宿主机端口映射到容器的 `443`。 |
| 将 HTTP 请求跳转到 HTTPS | 将 `HTTPS_PORT` 设为对外发布的 HTTPS 端口，例如 `443` 或 `8443`。容器内监听 `80` 和 `443`。 |
| 通过可信前置代理传递客户端地址 | 前置代理负责管理 `X-Forwarded-For` 时，设置 `USE_LB=0`。默认的 `USE_LB=1` 会将转发头设置为直接连接方的地址。 |
| 启用 IPv6、调整请求体大小上限或关闭压缩 | 分别使用 `USE_IPV6=1`、`CLIENT_MAX_BODY_SIZE` 和 `GZIP=off`。 |
| 关闭后端路由或启用企业组件路由 | 设置 `CORE_ENABLED=0` 可关闭 Core 路由。`KOKO_ENABLED=0` 关闭 Koko 和 Kael 路由，`KAEL_ENABLED=0` 仅关闭 Kael 路由。`USE_XPACK=1` 会启用 JDMC，同时启用 Razor，后者可通过 `RAZOR_ENABLED=0` 关闭。 |

Helm 挂载 `/etc/nginx/sites-enabled/jms.conf` 时，启动脚本会将该文件用作站点配置。请通过 Chart 配置管理 TLS 和组件路由。

### 怎么从源码构建镜像？

在仓库根目录运行 Docker Buildx Bake。它会构建 Lina 和 Luna 依赖，并默认将选中的 Web 镜像加载到 Docker。构建 EE 时还会构建 CE，并拉取 `Dockerfile-ee` 中固定的 `jumpserver/web-static` 镜像。见 [`docker-bake.hcl`](./docker-bake.hcl)。

```bash
VERSION=dev docker buildx bake       # jumpserver/web:dev-ce
VERSION=dev docker buildx bake ee
```

构建 EE 的节点需有权限拉取 `registry.fit2cloud.com/jumpserver/jumpgate`。JumpGate 独立发版后，在 `Dockerfile-ee` 中一起更新镜像标签、多架构清单摘要和 Git 提交号。BuildKit 自动选择目标架构，Web 校验两项信息，只复制程序、控制台、国密库和许可证。社区版不依赖 JumpGate。

可通过 `LINA_BRANCH` 和 `LUNA_BRANCH` 指定前端分支，设置 `PUSH_ENABLED=true` 将选中的 Web 镜像推送到镜像仓库。

如果构建器已能找到 `jumpserver/lina:${VERSION}` 和 `jumpserver/luna:${VERSION}`，可以直接构建 CE。

```bash
VERSION=dev
docker buildx build --build-arg VERSION="${VERSION}" \
  -t "jumpserver/web:${VERSION}-ce" --load .
```

### 海光虚拟机兼容性

部分海光虚拟机将一级数据缓存行大小报告为 1，导致 [NGINX 初始化 SSI 哈希表失败](https://github.com/nginx/nginx/issues/1555)。AMD64 镜像通过 `load_module` 加载 `ngx_cacheline_module.so`，仅在 NGINX 检测到该异常值时使用编译期默认值。其他架构跳过模块构建和加载。自定义挂载整个 `nginx.conf` 时，需保留镜像中的 `load_module` 行。

升级 NGINX 基础镜像时，请核对对应版本的官方源码包，并更新 [SHA256SUMS](./nginx-cacheline/SHA256SUMS)。模块与 NGINX 版本必须匹配。

### 更新安装包或录像播放器时，要重建哪个镜像？

| 资源 | 版本文件与下载脚本 | 需要重建 |
| --- | --- | --- |
| 桌面客户端或 WebLite | [`client-version.txt`](./client-version.txt) · [`client.sh`](./client.sh)。`CLIENT_VERSION` 和 `WEBLITE_VERSION` 分别固定 Luna 中的两个发布版本。桌面客户端保留 `Client_<ver>_*` 兼容软链接。 | 仅 EE |
| 录像播放器、Tinker、DBX、OpenSSH 或 `mongosh` | [`versions.txt`](./versions.txt) · [`static.sh`](./static.sh)。更新版本时同步修改 `versions.txt` 注释中列出的 JumpServer 关联位置。 | 先重建 `web-static`，再引用新的基础镜像标签重建 EE |

使用 `Dockerfile-static` 在本地构建离线资源镜像。

```bash
docker buildx build -f Dockerfile-static -t jumpserver/web-static:dev --load .
```

## 许可证

Copyright (c) 2014-2026 FIT2CLOUD, All rights reserved.

本项目基于 GNU General Public License version 3（GPLv3）许可，与 [JumpServer 主仓库](https://github.com/jumpserver/jumpserver)一致。完整许可文本请参阅 [LICENSE](LICENSE)。
