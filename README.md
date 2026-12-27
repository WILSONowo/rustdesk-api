# RustDeskRev 账号 API

基于 [rustdesk-api](https://github.com/lejianwen/rustdesk-api) 的账号与管理服务。提供邮箱验证、注册审核、通讯录、客户端资源和诊断统计。配套前端入口为 `/_admin/`。

本版本仅随包提供管理后台。未包含旧版浏览器远控及其第三方分析 SDK。升级时保留 web-client 为 0，避免挂载旧版静态目录。

[客户端更新服务](deploy/UPDATES.zh-CN.md)提供签名版本清单、更新日志及安装包下载。

## 部署

使用前配置实际域名、服务器公钥和 SMTP。仓库中的地址仅为示例。不要将邮件凭据、JWT 私钥、用户数据库或备份提交到 Git。既有账号环境升级请按[部署说明](deploy/MP5.1.zh-CN.md)操作。发行镜像默认检查已有账号库，空白实例请参考 Dockerfile.source 单独初始化。

客户端使用 HTTPS API 地址登录。ID 与中继服务独立配置。部署本 API 不会自动更改客户端的诊断接收站点。

## 复核与构建

[依赖锁](.github/release-sources.json) 记录配套前端与服务端的精确提交。先检出这两份提交并初始化服务端子模块，再按前端说明构建 dist。以下示例假设两个目录与本仓库并列。

```sh
python3 tools/check_release.py ../web ../server
CGO_ENABLED=1 go test -race -count=1 ./service/diagnostics ./http/controller/diagnostics ./http/router
CGO_ENABLED=1 go build -mod=readonly -buildvcs=false -trimpath -tags 'netgo osusergo timetzdata sqlite_omit_load_extension' -ldflags='-s -w -linkmode external -extldflags -static' -o apimain ./cmd
```

使用 Go 1.26.12。将已核对的 dist 内容放入 resources/admin。手动验证流程只构建并检查，不向镜像仓库写入内容。查看[许可原文](LICENSE)和[上游说明](README.upstream.md)。
