# iOS（Safari 与主屏 web app）

iOS 上所有浏览器都是 WebKit。这里收 iOS 特有的输入、键盘、滚动和主屏 standalone 行为；与 macOS Safari 共有的渲染问题见 [webkit.md](webkit.md)。

每条的格式：事实 / 后果 / 我们的处理 / 复现与验证 / 观察时间。

## 键盘与输入

### 点按钮时输入框在合成的 mousedown 上失焦
- 事实：iOS 在 touchend 之后才合成 mousedown，textarea 的失焦发生在这一步。在按钮上拦 `pointerdown` 拦不住，拦 `mousedown` 才行。
- 后果：点发送按钮会收起键盘，约 150–250ms 后 visualViewport 触发 resize，整页重排，消息列表一帧跳过大半行程。
- 我们的处理：`src/components/chat/ChatInput.vue` 的发送按钮上加 `@mousedown.prevent`，键盘保持打开，和键盘上的"发送"键行为一致。
- 复现与验证：模拟器主屏 web app 里聚焦输入框后点发送，看键盘是否收起（修复后 32/32 不收）。
- 观察：iOS 27 模拟器，2026-10。

### 第三方输入法区分"发送"和"换行"要靠 `enterkeyhint="send"`
- 事实：textarea 不带 `enterkeyhint` 时，第三方输入法的轻点回车和长按换行产生完全相同的事件（`keydown` Enter/13，`isComposing=false`，`inputType=insertLineBreak`）。带 `enterkeyhint="send"` 后回车键显示为"发送"：轻点仍是 Enter；长按选换行时是 `key="\n\n"`、keyCode 229 的 keydown，加 `insertParagraph`。
- 后果：用"非 Shift 的 Enter 就发送"判断时，长按换行也会把消息发出去。改成"触屏上 Enter 一律不发送"也不对，键盘上的发送键就失效了。
- 我们的处理：`src/components/chat/ChatInput.vue` 的 textarea 写 `:enterkeyhint="editing ? 'enter' : 'send'"`，按键处理逻辑不需要为 iOS 开分支。
- 复现与验证：在静态探针页上记录 keydown、keypress、keyup、beforeinput、input、composition 事件，在真机上用第三方输入法分别轻点回车和长按换行，对比两次的事件序列。
- 观察：iOS 27 真机，2026-10。

### 键盘打开时文档有一段可滚范围，`overscroll-behavior: contain` 拦不住
- 事实：主屏 web app 里即使 `html` 是 `overflow:hidden`，键盘打开后文档仍可滚动约 `innerHeight − visualViewport.height`。列表已经在底部时继续上滑，手势会交给文档并产生橡皮筋回弹。列表上的 `overscroll-behavior-y: contain` 没用，只有在 `html` 上写 `overscroll-behavior-y: none` 才管用。
- 后果：整页被往下拖再弹回。按 visualViewport 校正 `#app` 位置的逻辑总是晚一帧，回弹期间 `#app` 来回抖十几到二十几次，最大偏移约 148px。
- 我们的处理：`src/assets/styles/base/base.css` 给 `html` 加了 `overscroll-behavior-y: none`。
- 复现与验证：模拟器主屏 web app，打开键盘，把列表滚到底后继续上滑。修复后 12/12 次没有偏移，往下滑翻旧消息正常。
- 观察：iOS 27 模拟器，2026-10。

### 键盘上方的浮动表单辅助条不计入 visualViewport
- 事实：iOS 27 键盘上方有一条浮动的表单辅助条（↑ ↓ ✓），`visualViewport.height` 没有把它算进去。
- 后果：贴着键盘顶部摆放的内容会被它盖住，composer 底部那一行和发送按钮的下半部分被遮挡。XCUITest 点按钮中心会点到辅助条上，页面只收到 textarea 的 pointerdown。
- 我们的处理：还没有处理，是已知问题。测试里点按钮的上半部分，写法见 [testing-tools.md](testing-tools.md#ios-模拟器与-xcuitest)。
- 观察：iOS 27.0 模拟器，2026-10。

### 原生文件来源菜单打开时就定好锚点，随后收起键盘
- 事实：`<input type=file>` 打开的 `WKFileUploadPanel` 在弹出时就确定菜单锚点，正式版锚在点击位置。菜单出现后 WebKit 调用 `resignFirstResponder`，键盘收起。网页既拦不住收键盘，也改不了锚点。
- 后果：键盘收起后页面跟着 visualViewport 重新布局，菜单还留在原位，看起来悬在半空。
- 我们的处理：`src/components/chat/ChatInput.vue` 的 `openImagePicker` 打开选择器之前调用 `holdVisualViewport()`（`src/shared/composables/useVisualViewport.ts`），冻结应用布局；input 的 `@change` / `@cancel` 触发 `settleImagePicker` 后再释放。
- 复现与验证：主屏 web app 里先聚焦输入框，再点上传图片，看来源菜单是否悬空。
- 观察：读 WebKit 源码确认，2026-10。WebKit 主干后来把锚点改到了 input 的元素框（隐藏的 input 仍然锚在点击位置），哪个 iOS 版本开始带上这个改动：待核实。

## 触摸与滚动

### 惯性滚动中写 `scrollTop` 停不住滚动
- 事实：iOS 惯性减速期间写 `scrollTop`，只在那一帧生效，下一帧就被原生减速曲线覆盖。在滚动区外面点一下（例如浮在列表上方的按钮）也不会停止惯性。要丢掉剩余速度，得把 scroller 设成 `overflow-y: hidden` 并保持一个完整的渲染帧（双 rAF 后恢复）；同步切换或只隔一个 rAF，浏览器都察觉不到。
- 后果：快速上甩后点"回到底部"，程序滚动和原生惯性交替生效，最后停在离底部一千多像素的地方。
- 我们的处理：`src/components/chat/messageBubble/useStickToBottom.ts` 的 `stopMomentum`，只在触摸惯性之后执行（经典滚动条在那一帧会让出 gutter，导致宽度跳动）。"是否还在惯性中"由 `releaseTouch` 设置的 `flinging` 判断：最后一次滚动输入是拖动就算。不用"150ms 内没有滚动事件"来判断，因为主线程忙的时候这个判断会误判。
- 复现与验证：真机上快速上甩，惯性还没停时点回到底部按钮，看最终是否落在底部。模拟器的做法见 [testing-tools.md](testing-tools.md#ios-模拟器与-xcuitest) 里制造真实惯性的部分。
- 观察：iOS 27 真机，2026-10。

### 按下期间页面插入节点，这次点按只派发 mouseover
- 事实：手指按下后、抬起之前，如果页面插入了新节点（例如虚拟列表在惯性中挂载一行），iOS WebKit 对这次点按只派发 `mouseover`，没有 mousedown、mouseup、click；`pointerup` 照常派发。看起来是 WebKit 把这次点按当成了"展开悬停内容"。这个机制没有对照 WebKit 源码核实，现象已经测到。
- 后果：浮在滚动内容上方的按钮，约 1/4 的点按没有反应。
- 我们的处理：`src/components/chat/BackToBottomButton.vue` 在 `pointerType !== 'mouse'` 的 `pointerup` 上触发（`release`，会检查落点在按钮内），并跳过同一次按压随后到来的 click；键盘触发的 click（`detail === 0`）照常生效。
- 复现与验证：用 XCUITest 甩出真实惯性后点按钮，同时用 MutationObserver 记录 DOM 变动时间线。被吞掉的点按都在按下后 25–80ms 内有一次行挂载。
- 观察：iOS 27 模拟器 Safari，2026-10。

## 主屏 web app（standalone）

### 视口高度有两种状态，根盒放得进短的那种就一直保持短
- 事实：standalone 模式下视口有两种状态：满屏，或者屏幕高度减去顶部安全区。`html`/`body` 比短视口高时视口会撑回满屏，放得进就保持短。`100%` 和 `100dvh` 都跟着视口走，形成自洽循环，最终落在哪种状态取决于启动时的初始值；`vh`/`lvh` 始终是满屏。
- 后果：真机底部露出一条背景色长条。模拟器启动时正好落在满屏状态，所以看不出问题（用 `100dvh` 修复时，模拟器上通过、真机上无效）。
- 我们的处理：`src/assets/styles/base/base.css` 写了 `@media (display-mode: standalone) { html, body { height: 100lvh } }`。浏览器标签页里保持 `100%`，因为那里的 `lvh` 会延伸到工具栏下面。
- 复现与验证：必须在真机上验证。用 Safari Web Inspector 连上主屏 web app，在控制台读 `innerHeight`、`visualViewport.height` 和 `matchMedia('(display-mode: standalone)').matches`。
- 观察：iOS 27.0.1 真机加 iOS 27 模拟器，2026-10。

### 路径离开启动路径的前缀，地址栏就会一直显示
- 事实：iOS 主屏 web app 只在 URL 路径保持在保存时启动路径的前缀之内时隐藏地址栏，跳到兄弟路径后地址栏会一直显示。
- 后果：新加一个与 `/chat` 平级的全页路由，进去后顶部会多出一条地址栏。
- 我们的处理：全页路由都放在 `/chat/*` 下面（`src/router/chatRoutes.ts`、`src/router/index.ts`，例如 `/chat/c/:id`、`/chat/settings/...`）。`public/manifest.webmanifest` 的 `start_url` 是 `/chat`，`scope` 是 `/`。
- 观察：真机验证，2026-10。

### 已添加的主屏图标不会跟着 manifest 更新
- 事实：iOS 不会升级用户已经添加的主屏快捷方式，改 manifest（scope、start_url 等）只对重新添加的图标生效。"添加到主屏幕"也不读 manifest 的 display，仍然要靠 `apple-mobile-web-app-*` meta 标签。
- 后果：改了 manifest 以后，用户的旧图标仍然按旧配置运行，看起来像修复没有生效。
- 我们的处理：`index.html` 保留 `apple-mobile-web-app-capable` 等 meta 标签，manifest 的 `scope` 固定为 `/`。改 manifest 后要告诉用户删掉旧图标重新添加。
- 观察：2026-10。

### 系统边缘侧滑返回就是 `history.back()`，而且快照动画先播完
- 事实：主屏 web app 自带边缘侧滑返回，效果等同于 `history.back()`（和 Android 的返回键一样）。系统先用页面快照播放滑动动画，等页面收到 popstate 时动画已经结束了。
- 后果：自己写的返回手势会和系统手势冲突。popstate 之后如果再播一遍应用自己的转场，用户会看到两次动画。
- 我们的处理：会话是路由 `/chat/c/:id`，返回列表完全交给系统。`src/shared/composables/useNativeTraversal.ts` 区分应用内的返回（都走 `backInApp`）和系统返回；系统返回时 `src/layout/ChatLayout.vue` 加上 `mobile-native-back` 类，关闭会话层的过渡动画。快照本身的问题见 [webkit.md](webkit.md#侧滑返回快照)。
- 观察：2026-10。

### 后台的主屏 web app 会被系统按内存回收，网页阻止不了
- 事实：iOS 会按内存压力回收后台的主屏 web app，没有任何 Web API 能阻止。Cache Storage 存在磁盘上，不占内存，所以预缓存不会提高被回收的概率。
- 后果：容易把冷启动白屏归因到"被回收"，然后在这个方向上浪费时间。我们排查到的白屏原因是旧构建（预缓存的 index.html 指向已经不存在的入口 chunk）和网络阻塞。
- 我们的处理：`index.html` 里内联的 `stale-build-recovery` 脚本在入口 chunk 加载失败时先重载一次，再失败就绕过 Service Worker 重载；懒加载 chunk 的失败由 `src/shared/lib/staleBuildRecovery.ts` 转发给它。`src/router/restoreLastConversation.ts` 在冷启动时直接恢复到上次打开的会话。也就是让冷启动快，并且回到原来的状态。
- 观察：2026-09～10。另有说法是 ITP 会在约 7 天不打开后清掉 Service Worker 和缓存，主屏 web app 是否同样适用：待核实。

### 低电量模式把 rAF 限到 30fps
- 事实：iOS 低电量模式下 `requestAnimationFrame` 最多 30fps，实测约 25fps。去掉毛玻璃没有区别。
- 后果：可能把真机上的掉帧错误地归因到毛玻璃或自己的代码。
- 我们的处理：代码不需要处理。测动效性能前先确认低电量模式已经关闭。
- 观察：iOS 27 真机（120Hz），2026-10。

### Service Worker 接管页面后，`keepalive` fetch 送不到
- 事实：主屏 web app 里，Service Worker 接管页面以后，带 `keepalive: true` 的 fetch 上报不再到达服务器，换成普通 fetch 就能到达。
- 后果：依赖 keepalive 的上报会悄悄丢失。
- 我们的处理：探针和调试上报改用普通 fetch。`src/shared/services/clientExecutor.ts` 撤销执行器的请求仍然带 `keepalive: true`，送不到时由服务端 90 秒的租约兜底；在主屏 web app 里它是否受这个问题影响：待核实。
- 观察：iOS 27 模拟器主屏 web app，2026-10。

### 部分 iPhone 网络路径会扣住 SSE 的上一帧
- 事实：部分 iPhone 网络路径会把 SSE 响应的上一帧扣住，直到下一次写入才放行，最坏要等 30s。Mac 上的 Chrome 没有这个现象。具体是哪一层（系统、运营商还是代理）在缓冲：待核实。
- 后果：流式回复的最后一段迟迟不出现，界面看起来卡住了。
- 我们的处理：服务端每 2 秒写一次 keepalive 注释帧，把被扣住的帧顶出去。前端 `src/features/chat/composables/useConversationActivity.ts` 在页面可见时，连续 20 秒没收到活动流的任何字节才判定连接已断。
- 观察：线上录制统计，2026-10。
