# 独立下载服务

Alpine 主机为 revsync 建立无登录账号，创建 /srv/rustdeskrev/published 交给该账号，权限 0755。安装 revsync 到 /usr/local/bin，revsync.initd 到 /etc/init.d/revsync，权限 0755。以该用户、umask 022 运行 `revsync seed 1.1.2 /path/to/verified-feed`，目录应为上一正式版的完整签名目录。

将 Web 构建的 download.html 放在 /srv/rustdeskrev/site/，在原 HTTPS server 引用 nginx.inc，通过 nginx -t 后重载。启用 OpenRC 服务，账号容器挂载 /run/rev-sync:/run/rev-sync:ro 并使用 GID 10001。控制套接字只提供状态、检查和同步。管理员可在客户端资源页面操作。

每五分钟检查正式版。发布时将签名 latest.json 和七个包一起上传到同一正式版。校验通过后自动切换，最多保留服务管理的三个版本。状态 synced 指本次进程最近完成的同步，direct_files 指八个文件中改用 GitHub 直连的数量。通过 /download、/api/rev/version/latest 和清单地址核对版本、摘要与断点续传。

回退时先停止并禁用 revsync，在 published 内使用临时符号链接原子替换 current，指回保留的 versions/版本号。完全撤回时恢复原 Nginx 配置及账号容器的只读目录、镜像和配置。保留实时数据库与签名文件。重新启用前先处理需撤回的正式版。
