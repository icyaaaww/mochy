# Mochy Web

Mochy 的 Web 前端：Vue 3 + TypeScript + Vite，包管理用 Bun。后端是本仓库根目录的 Go 模块。

## 快速开始

本机单机形态的后端只认它的启动令牌。配了 `MOCHY_LAUNCH_TOKEN` 时，开发服务器把 `/api` 代理到 http://127.0.0.1:52538 ，替页面自己的请求带上这个令牌，所以后端和开发服务器要用同一个值（至少 26 个字符）：

```bash
bun install
cp .env.example .env.local   # 把 MOCHY_LAUNCH_TOKEN 填成 openssl rand -hex 16 的输出
bun run dev
```

已经有 `.env.local` 的，不用覆盖：把里面的 `VITE_API_BASE_URL` 清空（填了地址就会直接跨域请求，不走代理），再加上 `MOCHY_LAUNCH_TOKEN`。

另开一个终端，在仓库根目录用同一个令牌起后端：

```bash
MOCHY_LAUNCH_TOKEN=<同一个值> GOWORK=off go run ./cmd/server --dsn sqlite:$HOME/.mochy-dev/db --state-dir $HOME/.mochy-dev/state
```

然后打开开发服务器的地址。令牌只加在来自本机的请求上，用 `--host` 开到局域网时，别的设备的请求不会带上它；同源检查仍由后端做，浏览器里别的网站借不到它。代价是开发服务器开着时，本机的其他程序不用令牌也能经它访问后端。

不用开发服务器时，也可以先 `bun run build`，再给后端加上 `--frontend-dir web/dist`，从 http://localhost:52538 打开：后端托管页面时会自己给浏览器发登录 cookie。

## 常用命令

```bash
bun run build         # 生产构建
bun run type-check    # vue-tsc
bun run lint          # eslint
bun run format:check  # prettier
bun run test          # vitest
```

## 技术栈

- Vue 3、Vue Router、Pinia
- Vite
- Axios
