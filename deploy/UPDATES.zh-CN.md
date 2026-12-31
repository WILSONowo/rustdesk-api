# 正式版独立分发

从 1.1.3 起，默认使用 revsync 和 Nginx 提供查新与下载，操作见 release-service/README.zh-CN.md（源码 deploy/revsync）。客户端版本切换无需重建账号服务。

## 旧版 API 挂载方式与回滚

# 客户端更新服务

更新服务复用现有 HTTPS 入口和 API 进程。版本、日志和安装包允许匿名访问。账号、设备信息、服务器导入代码和诊断报告使用各自原有接口。

1. 在客户端仓库中按 `tools/release/UPDATES.zh-CN.md` 构建和签名。核对 API 内嵌的 `http/controller/updates/rev.pub` 与客户端公钥一致。
2. 在服务器上保留旧版本目录和原服务配置。把验证过的完整签名目录放在新路径，例如 `/srv/rustdeskrev/updates/1.1.7`。目录包含 latest.json 和七个安装包。每个版本独立保存，发布后保持只读。
3. 将整个目录以只读方式挂载给 API，例如 `/srv/rustdeskrev/updates/1.1.7:/updates:ro`，设置 `REV_UPDATE_DIR=/updates`。按原流程重建 API 容器，保留已有数据和密钥。启动时校验清单签名、七个文件的大小和 SHA-256。校验失败会记录错误并暂停更新服务。账号服务继续运行。
4. 通过 HTTPS 检查版本接口、版本页面和七个安装包。EdgeOne 对版本查询使用不缓存策略。下载路径需允许 GET、HEAD、Range 请求，保留原始字节。账号和管理接口沿用现有缓存限制。

| 路径 | 行为 |
| --- | --- |
| GET /api/rev/version/latest | 返回已签名的版本清单。关闭服务时返回 204 |
| GET /api/rev/updates/1.1.7 | 显示当前版本更新内容、各平台下载链接与 SHA-256 |
| GET 或 HEAD /api/rev/updates/1.1.7/文件名 | 提供签名清单中列出的文件 |

示例中的版本号要替换为当前发布版本。API 每次启动加载一个固定版本。切换后，旧页面需要重新检查更新。清空 REV_UPDATE_DIR 并重新启动 API 可暂停分发。恢复上一次挂载与环境变量即可切回旧目录。客户端只接受更高版本。

客户端查询和下载使用固定的 `https://remote.neko-arc.top`，运行时无需访问 GitHub。自建其他发布渠道时，需同时替换客户端、签名工具和 API 中的域名与公钥，并重新构建。
