# 测试与复现工具的怪癖

jsdom、vitest、Playwright、iOS 模拟器 / XCUITest，以及探针和本地展示页。这些工具和真实浏览器的差距，会让测试通过但线上出错，或者反过来。

每条的格式：事实 / 后果 / 我们的处理 / 复现与验证 / 观察时间。

## jsdom

### `:empty` 把 Vue 的片段锚点算作子节点
- 事实：Vue 的 v-if/v-else 链全为假时，渲染出 `""` 文本、`<!--v-if-->` 注释、`""` 文本。按 Selectors 规范这些都不算内容，Chrome 和 Safari 里 `:empty` 为 true；jsdom 27 却判为 false（只有一个注释节点时判为 true）。
- 后果：用 `:empty` 写的样式，在 jsdom 里用 `matches(':empty')` 测出来的结果和浏览器相反。
- 我们的处理：`src/components/chat/toolCall/ToolCallBubble.background.test.ts` 的 `isCssEmpty` 按规范自己判断：只有注释和零长度文本的节点就算空。真实效果用 Playwright `channel: 'chrome'` 去量。
- 复现与验证：在 Playwright 的 Chromium 148 和 WebKit 26.4 里，一个只含注释和空文本的元素 `matches(':empty')` 为 true。
- 观察：jsdom 27，2026-10；2026-11 复核。

### 元素调用 `querySelectorAll`，选择器以自己的 id 开头并带 `:not()` 时会漏匹配
- 事实：jsdom 27.4 里，`el.querySelectorAll('#自己的id div:not(.x)')` 返回 0 个，浏览器（以及 `document.querySelectorAll`）返回 1 个。不带 `:not()` 的写法（例如 `#id .m`）能匹配到。md-editor 内部就用了这种以自身 id 开头的选择器。
- 后果：依赖 md-editor 内部查询的测试（例如 mermaid 渲染）在 jsdom 里静默找不到元素。
- 我们的处理：`src/shared/lib/mdEditorProxies.test.ts` 在本文件内 shim 了 `Element.prototype.querySelectorAll`，把 `#自己的id ` 前缀改写成 `:scope `，`afterAll` 里还原。
- 复现与验证：`<div id=r><div class=m></div></div>` 上，`r.querySelectorAll('#r div.m:not([x=y])')` 返回 0，`':scope div.m:not([x=y])'` 返回 1。
- 观察：jsdom 27.4.0，2026-11 实测。

### 没有 `innerText`，没有布局
- 事实：jsdom 没有实现 `innerText`（读出来是 undefined），也没有布局：`offsetHeight`、`getBoundingClientRect` 都是 0。
- 后果：md-editor 用 `innerText` 读图表源码，读不到；虚拟列表测不出可见范围。
- 我们的处理：`mdEditorProxies.test.ts` 用 `textContent` shim 了 `innerText`。虚拟列表相关的测试要 mock scroller 的 `offsetHeight`，并 stub 掉 `scrollTo`。
- 观察：jsdom 27.4.0，2026-11 实测。

### jsdom 没有 `inert` 属性，Vue 的 `:inert="false"` 会留下 `inert="false"`
- 事实：jsdom 的元素上没有 `inert` 这个 DOM 属性（`'inert' in el` 为 false），Vue 只能退回到 `setAttribute`，于是 `:inert="false"` 渲染成 `inert="false"`，而 `inert` 是布尔属性，只要存在就生效。真实浏览器里有这个 DOM 属性，Vue 会把它设成 false，属性被移除。
- 后果：同样的模板，在 jsdom 测试里元素处于 inert 状态（不可聚焦、不可点击），在浏览器里正常，测试和线上的行为不一致。
- 我们的处理：写成 `cond || undefined`，值为 false 时不渲染这个属性，两边行为一致。例子：`src/layout/ChatLayout.vue` 的 `:inert="listHidden || undefined"`。
- 复现与验证：Vue 3.5.25，jsdom 27.4 渲染出 `inert="false"`；Playwright Chromium 148 和 WebKit 26.4 里属性被移除。
- 观察：2026-11 实测。

### `Blob` 没有 `arrayBuffer()`
- 事实：jsdom 的 `Blob.prototype.arrayBuffer` 是 undefined。
- 后果：计算文件哈希的代码在 jsdom 环境里直接报错。
- 我们的处理：这类测试文件顶部加 `// @vitest-environment node`，例如 `src/features/cloud-space/lib/pool.test.ts`。
- 观察：jsdom 27.4.0，2026-11 实测。

### 样式读回的精度：jsdom 全精度，浏览器不是
- 事实：给 `el.style.width` 写 `123.456789px` 再读出来，jsdom 原样返回；Chromium 保留 6 位有效数字（`123.457px`，`1234.57px`）；WebKit 保留 6 位小数（`123.456789px`）。
- 后果：依赖"写进去什么就读出什么"的逻辑，在 jsdom 测试里通过，到 Chromium 上会因为舍入出错（例如拿读回的宽度去判断是否到达目标值）。
- 我们的处理：`src/components/chat/useToolBubbleWidthMotion.test.ts` 的 `roundOnReadback` 读回时舍入到 3 位小数。这只在 100–999px 范围内和 Chromium 的结果一致。
- 观察：Chromium 148 / WebKit 26.4 / jsdom 27.4，2026-11 实测。

### `getComputedStyle` 的缓存只对挂在 document 上的元素刷新
- 事实：jsdom 只为已经挂到 document 上的元素刷新 `getComputedStyle` 缓存：待核实（在 jsdom 27.4 上没能做出最小复现）。
- 我们的处理：只读文件、不需要 DOM 的测试，统一加 `// @vitest-environment node`。
- 观察：2026-10。

### `visibility:hidden` 期间 `focus()` 无效，jsdom 测不出来
- 事实：浏览器里元素在 `visibility:hidden` 期间调用 `focus()` 不会生效。jsdom 不计算可见性，照样能聚焦。
- 后果：面板还在隐藏状态时就调用 focus，测试通过，线上焦点却没有过去。
- 我们的处理：等面板可见以后再聚焦；焦点相关的行为要在真实浏览器里验证。
- 观察：2026-10。

## vitest

### `vmThreads` 池里，`vi.stubEnv` 不还原会漏到同一线程的下一个文件
- 事实：`vitest.config.ts` 用的是 `pool: 'vmThreads'`。同一个线程里的测试文件共用一个进程的 `process.env`，`isolate: true` 也挡不住；配置里也没开 `unstubEnvs`。某个文件调用 `vi.stubEnv(...)` 后不调用 `vi.unstubAllEnvs()`，这个值会留给同一线程之后运行的文件。
- 后果：表现为偶发的整文件加载失败，例如报 "No "xxx" export is defined on the mock"。是否触发取决于文件被分到哪个线程，同一个提交重跑可能就过了。
- 我们的处理：`src/shared/services/clientExecutor.test.ts` 在 `afterEach` 里调用 `vi.unstubAllEnvs()`。新写的测试只要用了 stubEnv，都要在 afterEach 里还原。`useAuth.test.ts`、`router/chatRoutes.test.ts`、`router/index.test.ts` 仍然在模块顶层 stubEnv 并且不还原，暂时没有引发问题。
- 复现与验证：CI 上出现"整文件加载失败、mock 少了某个导出"，而这次改动没有碰相关代码时，先怀疑 env 泄漏。
- 观察：vitest 3.2，2026-11。

### md-editor 图片缩放的 debounce 在组件卸载后触发
- 事实：md-editor 图片缩放功能里的 debounce 会在组件卸载后才触发，vitest 报一个 Unhandled Error（来自 `mdEditorProxies.test.ts`）。主分支在高负载下也会出现。
- 后果：容易被当成本次改动引入的回归。
- 我们的处理：当作已有的不稳定用例，不当回归处理。
- 观察：md-editor-v3 6.x，2026-10。

## Playwright

### 不画 backdrop-filter 的环境
- 事实：Playwright 内置 WebKit 完全不画 `backdrop-filter`；Chromium 的 headless shell 也不画 backdrop 模糊，只有完整的 Chromium 才画。
- 后果：截图里毛玻璃看起来"失效"了，其实是测试环境的问题。
- 我们的处理：截图验证毛玻璃，至少要用 `chromium.launch({ channel: 'chromium' })`。圆角裁切这类和 GPU 合成有关的问题，要用 `{ channel: 'chrome', headless: false, deviceScaleFactor: 2 }`。`e2e/composer-popover-glass.spec.ts` 检查的是计算样式，不看像素，所以在无头环境里也成立。Safari 上的毛玻璃，用 iOS 模拟器里的 Safari 打开一张结构相同的复刻页，等 10 秒以上再 `xcrun simctl io booted screenshot`（Safari 第一次启动常常是黑屏，重开一次）。
- 观察：Playwright 1.58–1.60，2026-10。

### iPhone 模拟要带 iPhone UA，而且没有 `mouse.wheel`
- 事实：TanStack Virtual 按 UA 判断是不是 iOS，并为 iOS 走一条单独的滚动补偿分支（见 [libraries.md](libraries.md#tanstack-virtual)）。桌面 UA 的 Chromium/WebKit 走不到这条分支。用 `devices['iPhone 13']` 模拟时 `hasTouch` 为 true，`mouse.wheel` 不能用。
- 后果：只用桌面 UA 测，iOS 上的跳动测不出来。
- 我们的处理：`e2e/long-conversation.spec.ts` 里有 `on an iPhone` 一组用例，展开 `devices['iPhone 13']`（去掉 `defaultBrowserType`），通过直接写 `scrollTop` 来触发滚动。
- 观察：2026-10。

### `context.setOffline(true)` 不会断开已经建立的 SSE
- 事实：Chromium 下 `context.setOffline(true)` 只让之后的新请求失败，已经建立的 SSE 长连接不会断开。
- 后果：用它测"断网后流式会怎样"，测的其实不是断网。
- 我们的处理：`e2e/queued-turns-offline.spec.ts` 同时用 `route.abort('internetdisconnected')` 让新请求失败，再配合 setOffline 触发浏览器的 online/offline 事件。要真正切断一条正在进行的流，需要在前后端之间放一个 TCP 代理，直接销毁 socket（曾经的做法，仓库里现在没有）。
- 观察：2026-10。

### 页面使用虚拟时钟时，`waitForFunction` 可能永远不再检查
- 事实：`frame.waitForFunction` 的轮询是在页面里靠页面自己的计时器（rAF 或 setTimeout）驱动的。页面把这些计时器换成了一个暂停的虚拟时钟时，第一次没满足条件就再也不会重新检查，最后超时。
- 我们的处理：改成在 Playwright 这一侧循环调用 `frame.evaluate`。
- 观察：2026-10。

### 逐帧采样时，每一步之后要让页面跑过两个真实的 rAF
- 事实：ResizeObserver 的回调在渲染步骤里执行。只推进虚拟时间、不让页面真正渲染，RO 就不会回调。
- 后果：依赖尺寸变化的逻辑（例如重新定向动画）在采样里测不到。
- 我们的处理：每次推进之后，让宿主页面跑过两个原生 rAF 再读数。
- 观察：2026-10。

### 录屏时用 `page.mouse.wheel` 滚动，不要直接写 `scrollTop`
- 事实：我们的黏底逻辑（`useStickToBottom.ts`）把没有真实输入的 scroll 事件当成布局钳位，生成中会把它拉回底部。
- 后果：在桌面录屏或回放里直接改 `scrollTop`，会被拉回去。
- 我们的处理：桌面视口下用 `page.mouse.wheel`。移动端模拟没有 wheel，可以一次写一个远超阈值的 `scrollTop`：离底部足够远的跳转会被当成"远跳"而脱离底部，`e2e/long-conversation.spec.ts` 就是这么做的。
- 观察：2026-10。

### 某个 Playwright 版本里 `:has-text()` 选择器的 click 会卡死
- 事实：用 `:has-text()` 选择器去 click 会卡死：待核实（当时没有记下具体是哪个版本；现在仓库装的是 1.60.0，没有复测）。
- 我们的处理：改用 `locator(..., { hasText })`，等元素的盒子静止以后再用 `page.mouse.click` 点它的坐标。
- 观察：2026-11。

### 录屏的几个坑
- 事实：无头 Chromium 下 Playwright 录出的 webm 解码后全是白帧，需要抽帧时改用 WebKit；`recordVideo.size` 要等于 viewport：待核实（只在一次本地录制里观察到，没有做最小复现）。
- 观察：2026-10。

### 想 hook `CSSStyleDeclaration.prototype.width` 来追踪谁写了宽度，拿不到描述符
- 事实：Chromium 148 和 WebKit 26.4 上，`Object.getOwnPropertyDescriptor(CSSStyleDeclaration.prototype, 'width')` 都是 undefined，`width` 定义在子类的原型上。用展开语法复制描述符会丢掉 getter，inline 样式读出来变成 undefined。
- 我们的处理：调试时改为在源码里临时加日志，配合不压缩的构建（`--minify false`）。
- 观察：2026-11 实测。

## Service Worker 与构建对照

### 同一个 origin 下换了 dist，导航请求仍然拿到旧的 index.html
- 事实：workbox 的 `NavigationRoute`（vite-plugin-pwa 生成）从预缓存返回 index.html。同一个 origin 下把服务的 dist 目录换掉，页面拿到的还是旧构建。
- 后果：做"基线构建 vs 候选构建"对照时，两边可能跑的是同一份构建，结论无效。注入探针脚本做调试时也一样，旧的 SW 会返回缓存里没有探针的页面。
- 我们的处理：对照测试的服务器对 `/sw.js` 返回一个"自毁"版本：install 时 `skipWaiting`，activate 时清空 caches 并 unregister，不注册 fetch handler；或者直接对 `/sw.js` 返回 404。每个构建正式测之前先预热启动一次。HTML 里注入一个构建标识（例如 `window.__build`），探针把它画成屏幕上的色块，录屏里一眼就能看出每次运行的是哪个构建。
- 观察：2026-10。

## iOS 模拟器与 XCUITest

### 主屏 web app 只能由 XCUITest 驱动 SpringBoard 点图标启动
- 事实：`simctl launch com.apple.WebKit.PushBundle.<id>` 会被 FrontBoard 报 unknown；`simctl openurl webapp:<id>` 用的是私有 scheme，会被拒绝。可行的做法是写一个 XCUITest runner，驱动 `XCUIApplication(bundleIdentifier: "com.apple.springboard")`，翻页找到图标点开，用 `XCUIScreen.main.screenshot()` 截图。
- 观察：Xcode 26.6 + iOS 27 运行时，2026-10。

### Xcode 的 SDK 和模拟器运行时版本不一致时，`-destination` 偶发失败
- 事实：Xcode 26.6 只带 26.5 的 SDK，运行时却是 iOS 27，`xcodebuild -scheme … -destination id=…` 偶发报 "iOS 26.5 is not installed"。
- 我们的处理：先用 `-sdk iphonesimulator build-for-testing` 构建一次，再用 `xcodebuild test-without-building -xctestrun <DerivedData>/Build/Products/<副本>.xctestrun` 运行。环境变量写进 `TestConfigurations[].TestTargets[].EnvironmentVariables`。`.xctestrun` 副本必须留在 `Build/Products` 目录里。也可以绕开 xcodebuild，直接用 swiftc 编译宿主 app 和测试包，ad-hoc 签名后 `simctl install`。
- 观察：2026-10。

### 想在惯性滚动中点击，要先关掉 XCUITest 的"等待静止"
- 事实：XCUITest 在每个事件之前都会等 app 静止，也就是等惯性停下来。在惯性中查询元素也很慢，同样会等到惯性结束。
- 我们的处理：在运行时把 `XCUIApplicationProcess` 的 `waitForQuiescence*` 方法换成空实现；按钮坐标在开始之前查一次。`press(forDuration:thenDragTo:withVelocity:)` 配合 velocity 4000 可以甩出真实惯性，从抬手到点击的实际间隔约 1.2s。
- 观察：iOS 27 模拟器 Safari，2026-10。

### 从 x=0 拖动触发不了侧滑返回，要用 WKWebView 的测试 SPI
- 事实：XCUITest 从 x=0 开始 `press(...thenDragTo:)`，在 Safari、主屏 web app、普通页面里都触发不了返回手势（XCUITest 的返回按钮可以用）。要走真实的侧滑路径，需要自建一个 WKWebView 宿主 app，调用 `_beginBackSwipeForTesting` / `_completeBackSwipeForTesting`（通过 `@convention(c)` 转换调用），begin 之后立即抓名为 `SwipeSnapshot` 的图层的 IOSurface。`takeSnapshot(afterScreenUpdates: false)` 分不清新旧构建，不可靠；改用 `simctl io recordVideo` 录屏，再用 AVAssetReader 或 ffmpeg 逐帧判断。iOS 27 SDK 编译的宿主 app 必须接入 scene（SceneDelegate 加 `UIApplicationSceneManifest`），否则启动时在 `UIApplicationEvaluateRuntimeIssueForNoSceneLifecycleAdoption` 处 `EXC_BREAKPOINT`。
- 观察：iOS 27 模拟器，Xcode 26.6 / 27.1，2026-10。

### 键盘辅助条挡住按钮下半部分，标识符最长 128 字符
- 事实：iOS 27 键盘上方的浮动辅助条会盖住发送按钮的下半部分（见 [ios.md](ios.md#键盘上方的浮动表单辅助条不计入-visualviewport)）。`staticTexts` 的标识符不能超过 128 个字符。
- 我们的处理：点发送用 `send.coordinate(withNormalizedOffset: CGVector(dx: 0.5, dy: 0.15)).tap()`，点中心会点到辅助条上。长文本用 `label BEGINSWITH` 匹配。
- 观察：iOS 27.0 模拟器，2026-10。

### 模拟器只能验证到它碰巧落在的那种状态
- 事实：有些 iOS 行为取决于启动时的初始值（例如 standalone 视口有两种高度状态，见 [ios.md](ios.md#视口高度有两种状态根盒放得进短的那种就一直保持短)）。模拟器可能正好落在"好"的那一种。
- 后果：模拟器上验证通过，用户真机上无效。
- 我们的处理：和视口、安全区有关的修复，要在真机上读数确认。真机调试用 Safari Web Inspector 连接主屏 web app，控制台里只粘贴单行的 ES5 代码（粘贴多行模板字符串会报 SyntaxError）。
- 观察：2026-10。

### 模拟器的几个环境坑
- 事实：模拟器刚启动或主机负载高时，主屏 web app 全黑或加载 10–30s，等负载降下来再测。xcodebuild 跑完后进程会挂住，要手动结束。主机负载高时模拟器的帧间隔会到 80–150ms，正好能暴露依赖"150ms 窗口"之类时间判断的逻辑，可以拿来当压力测试。无头运行的模拟器（没开 Simulator.app）里聚焦 Safari 的输入框不弹软键盘，测键盘要在有界面的模拟器上：原因待核实（也可能是连接了硬件键盘）。
- 观察：iOS 27 模拟器，2026-10。

## 探针与本地展示页

### 探针本身会改变时序
- 事实：在 rAF、ResizeObserver、MutationObserver、setTimeout 外面包一层，给行设置 position，或频繁 fetch 上报日志，都会改变页面时序。我们遇到过：加上探针后短消息发送偶发卡死 1–3s，不加探针 32/32 都正常。主机高负载时 rAF 本身也会丢帧。
- 后果：拿带探针的运行结果下"有 bug / 没 bug"的结论，可能是探针造成的。
- 我们的处理：涉及正确性的结论，用一次不带探针的运行复核。演示页或探针页记录数值，用 input 事件加 setInterval，不依赖 rAF。
- 观察：2026-10。

### 在 Safari 上逐帧检查动画
- 事实：可以用 `document.getAnimations()` 拿到所有动画，`pause()` 后设置 `currentTime`，再用 `xcrun simctl io booted screenshot` 截图，逐帧看画面。
- 我们的处理：起一个同源的 mock 服务器，复用 `e2e/fixtures/agent-api.ts` 的路由处理来提供假后端，在页面里注入探针脚本；`/sw.js` 返回 404，否则旧的 SW 会返回不带探针的缓存页（见上面 Service Worker 一节）。每换一版探针就换一个端口，避开缓存。
- 观察：2026-10。

### `python -m http.server` 返回 HTML 时不带 charset
- 事实：Python 自带的 `http.server` 返回 `text/html` 时 Content-Type 不带 charset。页面自己没有声明 charset 时，中文会乱码成很长的字符串。
- 后果：乱码的长串撑开容器，看起来像横向溢出的 bug，其实是假象。
- 我们的处理：静态展示页的 HTML 骨架里都写上 `<meta charset="UTF-8">`。
- 观察：2026-10。

### 前端的 localStorage 键带命名空间和版本前缀
- 事实：`src/shared/lib/storage/appStorage.ts` 把键存成 `eino_flow_ui:v1:<键名>`，例如 `eino_flow_ui:v1:header_fade`、`eino_flow_ui:v1:immersive_chat`。
- 后果：测试或复现时直接写 `header_fade` 不会生效。
- 我们的处理：e2e 或手动复现时写完整的键。例如要进入非沉浸模式，设置 `eino_flow_ui:v1:immersive_chat=false`。
- 观察：2026-11 核对代码。
