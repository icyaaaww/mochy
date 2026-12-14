# Motion Lab 会话开发分析

本地入口 `chat-motion-lab.html`（仅 dev server 与 `vite.motion-lab.config.ts`，不进生产构建），管理员入口 `/chat/experience`（生产构建只含其 `experience-frame.html`）。聊天区域在独立 iframe 中运行生产 `ChatLayout / useChatShell / useChat`、API 调用、SSE parser、AG-UI adapter、store 和组件。本目录只剩本地入口（`main.ts`、`MotionLab.vue`）；回放 iframe、虚拟时钟和构造场景属于生产代码：iframe 入口是 `src/experience-frame.ts`（由 `experience-frame.html` 加载），与主应用共用 `src/router/chatRoutes.ts` 的聊天路由（含 `/chat/models` 重定向），只换成内存 history，不带主路由的登录/管理员守卫；虚拟时钟和构造场景在 `src/features/experience/lab/`（`clock.ts`、`scenarios.ts`、`scenarioBundle.ts`）。

```sh
bun run dev --host 127.0.0.1 --port 5411 --strictPort
```

访问 http://127.0.0.1:5411/chat-motion-lab.html 。管理员入口需要配置后端，权限与现有用量管理一致。

- 构造场景：26 组，包括 AskUserQuestion 离开、作答和超时。`scenarioBundle.ts` 按脚本写出客户端录制包（`client_snapshot`、`api_*`、`stream_*`、`ui_action`），`buildScenario` 返回 `{ bundle, stages }`，stages 只是时间轴标签。回放与客户端录制走同一入口：`createReplayTransport` + `transport.inputs`，运行时没有任何场景专用逻辑。发送、停止、切换分支、排队操作（立即发送、改投递时机、撤回、重试、刷新状态）和作答都是 `actions.ts` 统一清单里录制的 `ui_action`：聊天外壳构造一份 ChatActions 并 provide，组件与回放调用同一实例。作答在卡片提交入口记为 `answerQuestion`（参数为会话 id、tool call id、答案），回放按（会话 id, tool call id）找到已挂载的真实问答卡片填选并提交，由卡片自己发出的 answer 请求匹配场景脚本；构造场景用 `dom_click` 点击真实卡片，用 `page_focus` 表示离开/回到页面。
- 回放只返回录制内容：严格条目按顺序各用一次，不早于录制的响应时间；`repeat` 条目和快照里的首屏读取是随时间变化的服务端状态，取不晚于当前时刻的最新值。构造场景按严格规则播放：未录制的写请求直接失败，Lab 显示差异（`回放与录制不一致：…`）并停在此处。
- 提问场景保留 `feat/motion-lab-ask-user` 工作区的完整规则：有人查看时不计时，失焦后倒计时展开，返回后收起；开始作答后不再显示倒计时，无人作答超时不勾选任何选项。演示离开窗口为 15 秒，生产为 30 秒。
- 客户端录制：一轮一份，从发送/重新生成/继续/编辑的调用开始，到它的 promise 结束为止，封口后整轮一次上传。只录这些：开头的 `client_snapshot`（当前路径、偏好、本会话的 chat 状态，`api` 里只有本会话最近一次 `GET /api/branches/{id}/messages` 或 `/history` 的响应，即开始时的会话历史，外加 viewport 和版本）；入口和轮内本会话的 `ui_action`（如 `answerQuestion`、`stopStreaming`，回放靠它们推进）；原生发起请求（`POST /api/trees`、`/api/trees/{id}/fork`、`/api/branches/{id}/{messages,send-now,continue,regenerate}`，不含 `queue: true` 入队）的 `api_*`；这一轮 run 的 `GET /api/branches/{id}/events` 聊天流 `stream_*` 和 `stream_identity`，保留收到的字节、分片边界、顺序、客户端墙钟和单调时间；轮内本会话的 `GET /api/branches/{id}/{messages,history}`（流结束后的收尾读取）。全局读取（`/models`、`/channels`、`/agents`、`/memory/settings`、`/experience/consent`、`/model/settings`）、本会话的其他接口（inbox、tasks、questions、作答提交）、activity 流、health、页面跳转都不录。会话历史在没有录制时也只按引用保留原始响应文本，开轮时才脱敏（`[已脱敏]`）编码；发起请求体同样先脱敏，base64 附件保留。
- 真实录制：管理员入口打开即列出客户端录制（一轮一行，最新在前）。点开一行取该轮 bundle，再按 run 和账号翻页取全部服务端调用、逐个取 bundle，按服务端时间合成一条服务端 lane，由 `alignLanes` 与客户端对齐；iframe 打开后直接从发送那一刻开始播。宽松与严格只由来源决定：录制（库里的和导入的文件）一律宽松，stream 只按 path 匹配、各用一次，写请求没录到回 200 `{}`、读取没录到按接口不存在应答、请求体不同照常继续，都只提示不停播，录制里没有应答的请求在录制结束时以网络错误结束；构造场景按严格规则播放。
- 共享错误恢复：`useChat` 保留历史刷新前同一轮的 RUN_ERROR；新回复或不同历史分支取代它，生产和 Lab 使用同一实现。
- 虚拟时间仅影响 iframe：0.05–256 倍速、暂停、逐帧、下一事件、重播、定位。定位从初始状态快速重放：逐个逻辑帧推进，每帧后让出一个原生任务（页面以任务继续的工作，如读响应体，在 1x 时所在的帧内完成），每 120 帧原生渲染一次；无帧回调、舞台动画全部结束且无到期定时器的空闲帧一次跨过（渲染点不变），触发时刻与逐帧推进一致。真实采集时钟不受影响。
- 分析区可按端、账号、会话、run、模型、时间、回归集和是否出错筛选，查看原文并保存案例名称、标注和回归集标记；导出下载服务端保存的 bundle。选中的录制写入 URL（`?case=<id>`），刷新或打开链接时自动打开这一轮。

Chrome 启用 9222 CDP 后，仅通过 Bash 执行：

```sh
node scripts/verify-experience-lab.mjs
node scripts/verify-experience-roundtrip.mjs
```

`MOTION_LAB_URL` 可指定实验室地址；`SCENARIO` 可单独验证场景。前者检查全部 26 组构造场景、真实 ChatLayout、API 隔离、场景包按普通客户端录制回放、导入时缺少读取提示后继续、构造场景遇到未录制的写请求时报差异并停止，以及桌面和 390px 下的提问状态、实际提交、倒计时展开/收起中间帧；后者检查录制导入回放、暂停及一小时跨度的定位。

```sh
VITE_ENABLE_AUTH=false VITE_API_BASE_URL='' bunx vite build --config vite.motion-lab.config.ts
```

静态产物为 `dist-motion-lab/`，含回放 iframe，不包含主应用 Service Worker。

已知限制：

- 一轮编码后超过 16MB 时不再收 body，录制标记为不完整（truncated）。
- 会话历史读取的 body 脱敏后重新序列化，不保留原始字节；聊天流保留原始字节。
- 定位从初始状态重放，耗时随定位点之前的忙碌帧数增长，聊天区未虚拟化，行越多每帧越贵；跳过空闲帧只对长间隔有效。结论：dense 这类高密度长录制的末尾定位很慢，验证脚本默认不跑；真实录制的大部分时长落在可一次跳过的长间隔里，dense 只是压力上界。