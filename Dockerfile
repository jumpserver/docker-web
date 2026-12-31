ARG VERSION=dev
FROM jumpserver/lina:${VERSION} AS lina
FROM jumpserver/luna:${VERSION} AS luna

FROM nginx:1.31.11-trixie AS nginx-base
ARG APT_MIRROR=http://deb.debian.org

# Build only the compatibility module, keeping the official nginx executable.
FROM nginx-base AS cacheline-build
ARG TARGETARCH
COPY nginx-cacheline /module
RUN set -eu; mkdir /out; \
    if [ "$TARGETARCH" != amd64 ]; then exit 0; fi; \
    sed -i "s@http://deb.debian.org@${APT_MIRROR}@g" /etc/apt/sources.list.d/debian.sources; \
    apt-get update -qq; \
    apt-get install -y --no-install-recommends gcc libc6-dev make libpcre2-dev zlib1g-dev; \
    archive="nginx-${NGINX_VERSION}.tar.gz"; \
    curl -fsSL --retry 3 "https://nginx.org/download/$archive" -o "$archive"; \
    sha256sum -c --ignore-missing /module/SHA256SUMS; \
    tar -xzf "$archive"; \
    cd "nginx-${NGINX_VERSION}"; \
    ./configure --with-compat --with-http_realip_module --with-http_dav_module --add-dynamic-module=/module; \
    make modules; \
    install -D -m 644 objs/ngx_cacheline_module.so /out/usr/lib/nginx/modules/ngx_cacheline_module.so

FROM nginx-base AS web-nginx
COPY --from=cacheline-build /out/ /
COPY nginx.conf /etc/nginx/nginx.conf
RUN if [ -f /usr/lib/nginx/modules/ngx_cacheline_module.so ]; then \
        sed -i '1i load_module /usr/lib/nginx/modules/ngx_cacheline_module.so;' /etc/nginx/nginx.conf; \
    fi && nginx -t

FROM web-nginx
ARG TARGETARCH

ARG TOOLS="                           \
        ca-certificates               \
        wget                          \
        logrotate                     \
        "

RUN set -ex \
    && rm -f /etc/apt/apt.conf.d/docker-clean \
    && sed -i "s@http://.*.debian.org@${APT_MIRROR}@g" /etc/apt/sources.list.d/debian.sources\
    && apt-get update > /dev/null \
    && apt-get -y upgrade \
    && apt-get -y install --no-install-recommends ${TOOLS} \
    && wget https://github.com/jumpserver-dev/healthcheck/releases/latest/download/check_linux_${TARGETARCH}.deb \
    && dpkg -i check_linux_${TARGETARCH}.deb \
    && apt-get purge -y curl \
        nginx-module-xslt \
        nginx-module-njs \
        libxml2 \
        libxslt1.1 \
        libgd3 \
    && apt-get -y autoremove \
    && apt-get clean \
    && rm -f check_linux_${TARGETARCH}.deb \
    && rm -f /etc/nginx/conf.d/default.conf

WORKDIR /opt

COPY --from=lina /opt/lina /opt/lina
COPY --from=luna /opt/luna /opt/luna
ARG VERSION
COPY versions.txt /opt/download/versions.txt
COPY client-version.txt /opt/download/client-version.txt
COPY includes /etc/nginx/includes
COPY example /etc/nginx/example
COPY default.conf /etc/nginx/conf.d/default.conf
COPY https_server.conf /etc/nginx/sites-enabled/https_server.conf
COPY init.sh /docker-entrypoint.d/40-init-config.sh
