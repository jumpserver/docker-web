# JumpServer Web

JumpServer 的 LB Nginx Build 项目，其中包含 Lina, Luna 和一些静态安装包文件

## Docker 构建

```bash
VERSION=dev
docker buildx build --build-arg VERSION=${VERSION} -t jumpserver/web:${VERSION} . --load
```

## 海光虚拟机兼容性

部分海光虚拟机将一级数据缓存行大小报告为 1，导致 [NGINX 初始化 SSI 哈希表失败](https://github.com/nginx/nginx/issues/1555)。AMD64 镜像通过 `load_module` 加载 `ngx_cacheline_module.so`，仅在 NGINX 检测到该异常值时使用编译期默认值。其他架构跳过模块构建和加载。自定义挂载整个 `nginx.conf` 时，需保留镜像中的 `load_module` 行。

升级 NGINX 基础镜像时，请核对对应版本的官方源码包，并更新 [SHA256SUMS](./nginx-cacheline/SHA256SUMS)。模块与 NGINX 版本必须匹配。
