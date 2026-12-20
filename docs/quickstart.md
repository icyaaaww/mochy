# 从源码启动 Mochy

只想在本机试用，选单机版。三种方式任选一种，命令都从仓库根目录执行。

| 使用场景 | 启动方式 | 登录和存储 |
| --- | --- | --- |
| 在 Mac 上用独立窗口，让 Agent 操作本机 | [桌面版](#桌面版) | 本机单用户，SQLite |
| 在本机浏览器使用 | [单机版](#单机版) | 默认单用户，SQLite。也可接 OIDC |
| 已有数据库、对象存储和统一登录 | [云端部署](#接入-oidc) | OIDC、PostgreSQL、S3 |

准备一份干净的源码，安装 Bun 1.3.14 和 Node.js 22.12 或更高版本。桌面和单机还需要 Go 1.26 或更高版本，云端示例需要 Docker 和 Compose。

打开页面不需要模型密钥。开始对话前，在「设置 → 渠道 → 添加渠道」选择服务，填写连接信息，勾选模型并保存。

## 桌面版

在 macOS 上构建并打开应用。Intel Mac 把两处 `arm64` 换成 `amd64`。

```sh
scripts/desktop/build.sh dev dist/desktop darwin/arm64
open dist/desktop/Mochy-arm64.app
```

应用已内嵌网页，无需另起服务。需要用浏览器时，在菜单栏的 Mochy 图标下选择「Open in Browser」。

### 卸载与保留数据

**关窗只会隐藏窗口。** 卸载、备份或恢复前，等任务完成，从菜单栏的 Mochy 图标选择「Quit Mochy」，等应用完全退出。

卸载时，只把使用的 `.app` 移到废纸篓。上面构建的应用在 `dist/desktop/`，用安装脚本安装的 `Mochy.app` 默认在 `/Applications` 或 `~/Applications`。本地对话和附件会保留，重装后沿用原数据目录即可。

在访达按 `⇧⌘G`，输入 `~/Library/Application Support/mochy/desktop` 打开默认数据目录。用 `--state-dir` 或 `MOCHY_STATE_DIR` 改过位置的，以实际目录为准。**以下步骤只适用于桌面版独占的数据目录。请勿整体移动或替换共用目录。**

- **备份**时把整个数据目录复制到另一处私密位置。默认根密钥和数据库都在里面，妥善保管副本。若另设了 `MOCHY_ROOT_KEY`，恢复时还需沿用原值。
- **恢复**时先把现有数据目录移到别处保留，再把备份整份复制回原路径，避免合并或覆盖。启动 Mochy，核对对话和附件。

不要移动或删除默认目录的上一级 `mochy`，那里可能有独立电脑客户端的配对信息。按默认配置，备份不含本机技能（`~/.agents/skills`）、记忆（`~/.agents/memories`）和其他位置的工作文件。请保留这些文件，按需另行备份。

## 单机版

在 macOS 或 Linux 上构建网页和服务端。服务端会自动读取环境变量和 `configs/config.yaml`，请在没有其他部署配置的环境中操作。

```sh
(cd web && bun install --frozen-lockfile && VITE_API_BASE_URL= VITE_ENABLE_AUTH=false bun run build)
GOWORK=off go build -o ./server ./cmd/server
```

首次启动选一个空目录，重启沿用同一目录。

```sh
DATA="$HOME/.mochy-single"
mkdir -p "$DATA" && ./server --dsn="sqlite:$DATA/db" --state-dir="$DATA/state" \
  --frontend-dir=web/dist --model-catalog-url=off
```

打开 <http://127.0.0.1:52538/>。服务会给直连的本机浏览器设置登录 Cookie，所有人共用同一个身份。只在自己信任的电脑上使用，不要转发这个端口。示例关闭了远程模型目录更新，调用远程模型仍需联网。

按 `Ctrl+C` 停止服务。停机后备份整个 `$DATA`，其中 `db` 存数据库，`state` 存根密钥和上传的文件。要开发前端，见 [Web 开发指南](../web/README.md)。

## 接入 OIDC

单机多用户和云端部署都从这里开始。若正在试用单用户版，先停止服务。以下示例让页面和 API 共用一个 HTTPS 地址。把示例域名和客户端 ID 换成自己的值。

1. 在身份服务中注册应用，启用授权码流程和 PKCE（S256），允许 `openid profile email`。登记回调地址 `https://chat.example.com/api/auth/callback`。
2. 在仓库根目录创建 `configs` 目录，新建 `configs/config.yaml`。`provider` 必须与身份服务发现文档里的 `issuer` 完全一致。服务端默认在 `base_url` 后拼接 `/api/auth/callback`。

```yaml
server:
  base_url: https://chat.example.com
auth:
  enabled: true
  provider: https://id.example.com
  client_id: mochy
  frontend_url: https://chat.example.com
  cookie_secure: true
```

构建启用登录的网页。登录开关在构建时生效，这一步会替换 `web/dist`。

```sh
(cd web && bun install --frozen-lockfile && VITE_API_BASE_URL= VITE_ENABLE_AUTH=true bun run build)
```

- **单机多用户**执行 `GOWORK=off go build -o ./server ./cmd/server` 编译服务端。若有客户端密钥，用环境变量 `OIDC_CLIENT_SECRET` 传入。按[单机版](#单机版)的启动命令运行，把 `DATA` 换成新目录。启动后直接[检查服务](#检查服务)。
- **云端部署**继续下一节。

## 云端部署

[Compose 示例](compose.yaml) 用仓库里的 Dockerfile 构建服务端，挂载[接入 OIDC](#接入-oidc)时准备的网页和配置。先用一个实例跑通，准备好容器可访问的 PostgreSQL 数据库和可读写的 S3 存储桶。

在 `configs/cloud.env` 中填写下列值。只允许部署用户读取这个文件，不要提交到仓库。

```dotenv
MOCHY_DSN=postgres://USER:PASSWORD@db.example.com:5432/mochy
MOCHY_BLOB_URL=s3://YOUR_BUCKET?region=us-east-1
AWS_ACCESS_KEY_ID=YOUR_ACCESS_KEY_ID
AWS_SECRET_ACCESS_KEY=YOUR_SECRET_ACCESS_KEY
MOCHY_ROOT_KEY=YOUR_ROOT_KEY
OIDC_CLIENT_SECRET=YOUR_CLIENT_SECRET
```

- 首次部署用 `openssl rand -hex 32` 生成根密钥并妥善备份。重启和增加实例时沿用同一个值。
- 使用 S3 兼容服务时，按需在存储地址后加 `&endpoint=https://s3.example.com&use_path_style=true`。使用无密钥的 OIDC 客户端时，删除最后一行。

```sh
docker compose -p mochy -f docs/compose.yaml up -d --build
```

停止服务用 `docker compose -p mochy -f docs/compose.yaml down`，命名卷 `data` 会保留。

多实例共用 PostgreSQL、S3、根密钥和 OIDC 配置，每个实例独占自己的数据卷和监听端口。体验录制默认存在本地卷，需要跨实例读取时，用 `MOCHY_EXPERIENCE_BLOB_URL` 指向另一个共享的 S3 存储桶。

### 通过反向代理直传 S3

单机和多实例使用 S3 时，可以给浏览器和模型服务一个独立的 HTTPS 地址。桶仍保持私有，客户端凭短期签名上传或下载，文件不经过应用服务器。默认无需配置代理。如需完整的 L0–L3 分级交付方案（含 Caddy/Nginx、Cloudflare Worker、AWS CloudFront OAC/Lambda@Edge 模板与 `--check-delivery` 10 秒自检），见[文件交付分级部署指南](file-delivery.md)。

已有 S3 配置时，只需加 `MOCHY_PRESIGN_PUBLIC_ORIGIN=https://files.example.com`。同一选项按 `--presign-public-origin`、`MOCHY_PRESIGN_PUBLIC_ORIGIN`、配置文件 `storage.presign_public_origin` 的顺序取值。地址只含 HTTPS 协议、主机（域名用 ASCII 形式）和可选端口，可带末尾的 `/`。使用本地文件存储时设置此项会导致启动失败。

SDK 默认按 `blob_url` 指定的存储签名。原有的 `presign_endpoint` 在签名前指定另一个存储端点，适用于签名和服务端读写使用不同端点的部署。`presign_public_origin` 在签名后只替换交付地址。两项可同时用，任一项都声明签名链接可供公网访问，模型服务可能收到签名下载链接。服务端读写和签下载链接前的对象检查仍走 `blob_url`。体验录制不继承这两项。

- 只使用受信任的专用反向代理，固定回源目标并校验上游 TLS。回源时恢复 SDK 实际签署的 `Host`（含非默认端口）。路径式桶名留在路径中，虚拟主机式桶名在 `Host` 中，例如 `bucket.s3.example.com`。代理不可用客户端传入的主机选择上游。
- 原样转发 GET、PUT 的路径和转义、完整查询串、正文及签署头（包括长度、类型和校验头），保留下载响应头。禁止重写路径、重新签名和重定向。按应用来源配置浏览器跨域访问，允许预检和所需的上传头。
- 每次都由存储验签。禁用代理缓存，避免签名失效后仍能获取文件。完整链接等同临时授权，代理、上游和监控日志均应排除查询串、授权头和文件内容。

## 检查服务

单机和云端都可以在服务所在机器上执行以下命令。

```sh
curl -fsS http://127.0.0.1:52538/readyz
curl -fsS http://127.0.0.1:52538/api/capabilities
```

第一条应返回 `"ready":true`。第二条的 `form` 和 `identity` 在单机单用户时为 `single` 和 `local`，单机多用户时为 `single` 和 `oidc`，云端为 `cloud` 和 `oidc`。

使用 OIDC 时，先确认 `identity` 为 `oidc`，再通过同机 HTTPS 反向代理将整个站点转发到 `http://127.0.0.1:52538`，保留路径，支持流式响应和 WebSocket。打开站点，确认能跳转到身份服务、登录后回到 Mochy，再上传并下载一个测试文件。
