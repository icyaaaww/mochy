# 流式显示

本篇管一轮回复怎样一步步上屏：显示排队器、打字机与光标、停顿三点、断线续流、补发保持，以及哪些时候不该重播入场。动效的时长和曲线见 [../motion.md](../motion.md) 第 4 节，排队器的完整模型见 [../design/stream-display-sequencing.md](../design/stream-display-sequencing.md)，滚动跟随见 [scroll.md](scroll.md)，工具卡和思考见 [tools-and-thinking.md](tools-and-thinking.md)。

## 依赖的后端行为

出处是旧后端仓库的前端契约文档（SSE 帧、续流、时序假设几节）。

- 同一个块（chunk）编码出的事件共用一个整数 SSE `id`；从块 N 续流（`offset=N` 包含 N）时，块 N 重新编码出的事件序列和第一次完全一样。续流 `RUN_STARTED.resumeOffset` 大于请求的 offset 表示缺口。
- `RUN_STARTED` 带 `liveOffset` 就一定在积压写完后发一个不带 id 的 `CUSTOM replay_end`；前端不拿 `liveOffset` 去比事件 id。
- `from=round` 只补进行中这一轮，更早的轮次已经在数据库里；`RUN_STARTED.roundAfter` 指明最近已保存的消息 uid，包含被重试取代的半截输出。
- 运行结束且没有可重放的内容时，续流返回 404（不可重试）；同一分支上的运行一个接一个，续流里出现别的 `runId` 说明原运行已结束。
- `TEXT_MESSAGE_END` 在本轮所有工具调用之后才发，所以正文后面接工具时，正文的流一直开着。
- run 流每 2 秒写一条 `: keepalive` 注释帧，前端解析器跳过注释行。没有它，部分 iPhone 网络会把最后一帧扣到下一次写出（见 [../knowledge/ios.md](../knowledge/ios.md)「部分 iPhone 网络路径会扣住 SSE 的上一帧」）。

## 1. 显示排队器

### 重试时保留旧输出，默认折叠

后端保存半截输出后发 `CUSTOM round_discard`，带 `preserved: true`。前端保留该消息的文字、思考、图片和工具参数，立即折叠为「已中断的输出」，新尝试另起消息；旧内容不再占显示队列。未执行的工具显示「未执行」，参数不完整时显示「未执行 · 参数未完成」。刷新后按历史里的 `_superseded` 恢复同样的状态。

没有 `preserved` 的事件仍清理旧显示。停止和最终失败保留现有处理；收件箱撤回不改。

- 测试：`agUiStreamHandler.discard.test.ts`、`sessionMappers.test.ts`、`ChatCard.continue.test.ts`。

### 一轮回复按步骤依次出现，后继有数据时前一步快进收尾

一轮回复拆成步骤（思考、正文、一组工具）。后一步只在前一步完成后出现；某一步已定稿、后面的步骤已有数据时，它用收尾动画快进到完成态，下一步从出现动画接上流的最新状态。轮到时已定稿且有后继的步骤直接以完成态出现，不占出现时间，后面的步骤和它同一刻各自开行，不走补发的整批入场。

- 为什么：不排队时工具卡会插到还在打字的正文前面（一份录制里顺序倒置 19 次）；整批入场会让视图一帧跳到底（并行工具实测单帧 485px）。
- 代码：`src/components/chat/messageBubble/displaySequencer.ts` 的 `createDisplaySequencer`；`src/features/chat/utils/displaySteps.ts` 的 `buildDisplayPlan`。
- 测试：`displaySequencer.test.ts`「reveals a later step only after the earlier one is done」「reveals queued steps already final at once, completed, with the live tail, as no batch」。

### 并行工具合成一个步骤；完成后才到的数据只原地更新

同一 `sourceMessageId` 下连续的工具行是一组，全部定稿才算定稿。完成后才到的数据（后台工具结果、晚到的元数据）只原地更新，不回退阶段、不阻塞队列。

- 为什么：排队的前提是"后继到达，我的数据就不再变"，只有并行兄弟和后台工具不满足；不兜住，队列会被它们卡住。
- 代码：`displaySteps.ts` 的 `buildDisplayPlan`、`toolSettled`。
- 测试：`displaySequencer.test.ts`「treats a parallel group as one step that waits for every member」「keeps a done step done when its data reopens (late data updates in place)」。

### 不排队的情形：豁免行、历史基线、停止与失败

用户行、提示行、隐藏行、错误行（`exempt`）立即显示，它之前未完成的步骤立刻跳到最新状态（运行中的工具只出现、不收尾）。打开历史、切换会话、页面加载时首次出现的步骤直接显示，但仍在流中、已定稿而无后继的末尾步骤照常保持展开；不在流中时残留的"运行中"行视为已定稿。停止、失败、末条报错时所有步骤立即完成并快进。

- 为什么：否则用户刚发的消息会出现在排队中的回复上方；基线连收尾一起跳过，正在跑的末尾工具会立刻收起；残留运行行不视为定稿，队列会永远挂起。
- 代码：`displaySequencer.ts`（`SequenceFlags.baseline`、`live`、`snap`）。
- 测试：`displaySequencer.test.ts`「jumps every step before an exempt row mid-run to its latest state」「treats a stale unsettled row outside a run as final, never pending」。

### 换了显示的内容才算切换；202 的交接不算

聊天卡认一个"显示的是什么"：一份新会话草稿，或者一个会话加上盖在它上面的视图（地图节点、编辑、重试，见 [conversation-tree.md](conversation-tree.md)）。它一变就是切换：草稿换到另一份草稿、视图走了会话显示它自己、选中或换了地图节点、开出编辑或重试的视图、换到别的会话，都按切换处理：已有的消息照原样显示（不当成新气泡弹入），落到底部，保留的折叠状态、编辑框、消息菜单、路由提示行和计时行的符号都换成新的。草稿或视图发出的那一轮在 202 时变成新分支的会话，是同一画面接着走，不算切换：刚发出的气泡照常播完入场，计时行的符号和路由提示行原样留着。从演示会话发送也不算切换：那一轮开出的视图是演示会话显示的全部消息再接上这一轮，刚发出的气泡照常入场。回放的暂扣只看会话自己的；视图显示时不看会话的。

- 为什么：只按会话 id 判断时，两份草稿（都没有 id）之间切换不算切换，下一份草稿的消息会当成新气泡弹进来；视图走了 id 没变，整段历史也会当成新气泡；202 时 id 变了反而被当成切换，刚发出的气泡的入场被打断，工作中的符号重来。
- 代码：`src/features/chat/shownKey.ts` 的 `shownOn`、`goesOnAs`（卡片的 `shown` 和 `AgentChatCard.vue` 换会话时的 `startSession` 都用它）；`src/components/chat/ChatCard.vue` 的 `held`、`shown`、`scope`（`retainedState`、消息条数的 watch、`sequenceScope`、`cancelEdit`、`closeMessageMenu`、`DraftRouteHint` 的 key 和 `RunActivity` 的 `scope`）、`replayHeld`；`src/features/chat/types.ts` 的 `HeldSend.branch`
- 测试：`src/components/chat/ChatCard.shownScope.test.ts` 全部用例

### 步骤身份不随流里换 id 而丢

步骤 key 优先取本轮的 `sourceMessageId`，重复时退回源消息对象的渲染 key。

- 为什么：流处理会原地把临时 id 换成服务端 id，DB 重同步会换掉行对象；按 `msg.id` 当 key 会让已出现的步骤重新排队。
- 代码：`displaySteps.ts` 的 `buildDisplayPlan`。
- 测试：`displaySteps.test.ts`「keeps every step key when the stream swaps a row id in place」「keeps a tool step key when a resync replaces the row object of the same round」。

## 2. 打字机与光标

### 文字到达后约 0.8 秒内显示完；被截断的正文先打完再交棒

打字机按截止时间 `MAX_LAG_MS` 自动提速，倒计时用墙钟时间，不用钳过的帧间隔；工具输出收紧到 `budgetMs`。步骤出现前文字被门挡住，开门那一刻已排着的字一次显示。正文被后继截断时，排队器等气泡上报已全部上屏（`reportTyping`），最多 `TEXT_DRAIN_MS`，到时没上报也推进。

- 为什么：重 Markdown 帧约 80ms，按钳过的帧间隔倒计时实测超到 1.1 秒；快进一次刷出剩余文字会跳过几十上百个字；只靠组件回调推进，回调丢了队列会卡死。
- 代码：`src/components/chat/messageBubble/useStreamingText.ts`；`displaySequencer.ts` 的 `TEXT_DRAIN_MS`。
- 测试：`useStreamingText.test.ts`「keeps the bound in wall-clock time when frames are slow」；`displaySequencer.test.ts`「shows the rest at once if it is still typing when the wait runs out」。

### 显示文本扣住会来回变形的末尾

流式中，只由 `` ` ~ - = `` 组成的末行（保留缩进和 `>` 前缀，首行不扣）和网址还没打完的 Markdown 链接先不交给渲染。光标、淡入、MdPreview 共用同一个被扣住的值。

- 为什么：半截闭合的代码围栏会让块先长一行再缩回，`-`/`=` 会先闪成标题；在显示文本层扣住，不在布局或滚动层兜底。见 [../knowledge/libraries.md](../knowledge/libraries.md)「流式输出时，最后一行的标记字符会让上面的块变形再复原」。
- 代码：`src/components/chat/messageBubble/holdTrailingMarker.ts` 的 `holdTrailingMarker`；`src/components/chat/MessageBubble.vue` 的 `displayContent`。
- 测试：`holdTrailingMarker.test.ts`「holds a closing fence while its backticks or tildes are still arriving」「shows a link whose destination is still arriving as its text, not its source」。

### 正文后面紧接工具时，光标淡出而不播完整收尾

判定是正文步骤被快进（`fastForward`）且不是停止/失败快照。自然结束、停止、失败仍播完整收尾；交接后迟到的文字不让光标再出现。

- 为什么：完整收尾要等剩余文字淡入完，光标会和弹出的工具卡重叠约 0.7 秒；停止/失败快照也会置 `fastForward`，不排除会被误判成交接。
- 代码：`src/components/chat/messageBubble/useStreamCursor.ts`（`handedOff`）；`MessageBubble.vue` 的 `handedOff`（排除 `sequence.snapping`）。
- 测试：`useStreamCursor.test.ts`「fades from the handoff on instead of playing the exit」「keeps the full exit when the reply ends with nothing after it」。"停止/失败不算交接"无测试。

## 3. 停顿三点

### 流连着、列表 800ms 没有可见输出变化时，在最后一条回复后显示三点

常开，没有设置开关。"静止"看 DOM 不看数据（阈值 `STREAM_STALL_DELAY`）：只认文字和元素增删，属性变化、计划条目的计时刷新、移动、虚拟化在尾部之上挂卸行、三点自身都不算。不出现：等用户回答、重连中、渠道重试提示、压缩、补发保持、历史加载、分享预览；占位自带三点，渠道重试期间同样隐藏（重试提示可能在上一条工具行）；末行不是回复；纯文字回复流还开着；最终回复已说完（正文流结束且本轮没有工具行）。

- 为什么：工具结束到下一轮首字之间画面静止，读者分不清卡死还是在想；看数据会把打字机追赶、排队步骤、工具实时输出漏算或误算。
- 代码：`src/components/chat/useStallIndicator.ts` 的 `useStallIndicator`；`src/components/chat/ChatCard.vue` 的 `stallArmed`、`stallEligible`。
- 测试：`useStallIndicator.test.ts`「ignores rows virtualization mounts or unmounts above the tail」；`e2e/stall-indicator.spec.ts`「dots fill the silent gaps of a connected run and nothing else」。

### 三点至少显示 `STALL_MIN_SHOW_MS`，离场只看屏幕变化；新回复从三点里展开

冻结显示一小段后，显示在三点下面继续播放，屏幕上真有新输出才离场。自成一行的新回复从三点原地展开，其余离场与新内容同时收起。接替的是工具行时，上一行的下边距收窄成工具行的紧间距，在 layout 弹簧上收，不在接替那一帧跳。

- 为什么：离场若看数据，一次看不见的变化（结束事件、用量）就会让三点收起后长时间不再出现。
- 代码：`useStallIndicator.ts` 的 `useStallPill`；`ChatCard.vue` 的 `stallPill`；`MessageBubble.vue` 的 `stall-handing-off`（样式在 `messageBubble/styles/animations.css`）。
- 测试：`src/components/chat/ChatCard.stall.test.ts`「the next reply row takes the dots’ place: no row growth, no pop, its shell opens from them」「arguments streaming into a field the card does not show: the dots stay up, no loop」；`e2e/stall-indicator.spec.ts`「dots fill the silent gaps of a connected run and nothing else」（逐帧量接替的工具行和文字行）。

## 4. 断线续流

### 断线后按游标精确续接，不清屏、不重播

游标是 `{chunk, applied}`：最后应用的块 id 和该块已应用的事件数。续接用 `offset=chunk` 并跳过前 `applied` 个事件；页面加载的首次续流和"没游标但用过 `round`"时用 `from=round`，不回退到 offset 0。

- 为什么：早先断线会清屏并从检查点重播。已落库的内容以数据库为准，内存流只补进行中这一轮。改流、编码器、重连逻辑时必须保住下面的遍历测试。
- 代码：`src/features/chat/composables/useChat.ts` 的 `createRunFollower`（`resumeOnce`、`follow`），发送与页面加载共用。
- 测试：`useChat.reconnect.test.ts`「在第 %i 个事件后断线：续接结果与未断线完全一致，已显示的消息不被清空或重建」「页面加载续接在收到任何内容前断线：仍从进行中轮次起点续接，不重播 DB 已有轮次」。原页收到无结束帧的 HTTP EOF 后带游标续接，见 `e2e/live/chat-smoke.live.ts`。

### 缺口时先就地对齐数据库，再从本轮开头续接

`resumeOffset` 大于请求的 offset，或 `roundAfter` 不在屏幕上的历史里，都算缺口：丢掉这次读到的事件，强制重读这条分支（就地对账、保留气泡），再用 `from=round` 续接。

- 为什么：缺口里的内容已落库，猜测补齐只会错；`roundAfter` 兜住读历史和开流之间刚结束的一轮，否则那一轮的提问卡会丢。
- 代码：`useChat.ts` 的 `resumeOnce`（`roundGap`）。
- 测试：`useChat.reconnect.test.ts`「服务端已不再保留游标所在 chunk（gap）：先以 DB 就地收敛已落库轮次，再从进行中轮次起点续接」；`useChat.pendingQuestions.test.ts`「reloads the history before streaming that round, so the card is shown and pending」。

### 网络断线一直重连；服务端说运行已结束就立刻从数据库收敛

网络失败无限重连，退避 500ms 起翻倍、封顶 `MAX_RECONNECT_DELAY_MS`，有进展重新计时，`online` 时立刻重试。404 或续流里出现别的 `runId` 时立刻从数据库收敛；数据库也读不到时保留屏幕内容。"重连中"是运行级状态（运行计时的 `reconnecting`：续流经 `setRunReconnecting`，发送的那一轮直接写它的计时对象），不写进任何消息；`retryHint` 是后端渠道重试事件，与断线无关。断线横幅见 [runs.md](runs.md)。

- 为什么：工具在服务端跑时没有正在写的消息，重连状态挂在消息上会丢，写进正文会被当成回复。
- 代码：`useChat.ts` 的 `follow`、`setReconnecting`；`src/shared/api/request.ts` 的 `sleep`（`online` 时提前结束）。
- 测试：`useChat.reconnect.test.ts`「网络持续中断：一直重连（退避封顶 4s），提示与已显示内容保持，恢复后精确续接」「断线期间 run 已结束（404）：立即以 DB 收敛，不做无谓的退避重试」。

## 5. 补发保持

### 续流的积压先藏住，收到 `replay_end` 一次放出，整批各自入场

所有续接从发起请求（或 DB 重同步）起持有带令牌的补发保持（`replayHold`）；`replay_end` 撤销，旧后端没有 `liveOffset` 时 `RUN_STARTED` 即撤销，流结束、出错、补发中途断线也撤销，退避期间不保持；新发送不保持。撤销时这一批以最新状态出现，不打字；视口内自上而下错开，视口外直接出现，不做行高展开，读者停在历史里时位置不动。页面加载探测到运行中时，补发前先显示运行计时，接管流沿用同一计时对象（`beginRunProbe`、`endRunProbe`）。

- 为什么：补发的是已产出的内容，排队打字等于慢放一遍；断线不撤保持，积压会一直藏住；令牌保证旧续接的收尾撤不掉新续接的保持。
- 代码：`useChat.ts` 的 `createRunFollower`（`holdReplay`、`releaseReplay`）；`src/features/chat/stores/chatStore.ts` 的 `holdReplay`、`releaseReplay`。
- 测试：`useChat.reconnect.test.ts`「补发中途断线：撤销保持，退避期间不保持；按游标续接重新保持剩余补发」；`src/components/chat/ChatCard.replay.test.ts`「holds a replayed backlog off screen, then shows it at once with one staggered entrance」。

## 6. 不重播入场

### "要不要播入场"按已展示过的正文记录，不按消息上的标志

模块级 WeakSet（按原始正文对象）记录已展示过的正文和思考，只有第一次展示播入场；后来并进已挂载工具行的正文也要记录。

- 为什么：对账复用直播时的消息对象，`contentStreamEnded` 永久留在对象上；虚拟化卸载后重挂，标志会让早先直播过的回复重播"三点 → 文字"。
- 代码：`src/components/chat/messageBubble/useMessageBubbleEffects.ts` 的 `recordShownBody`。
- 测试：`ChatCard.stall.test.ts`「a reply merged into a mounted tools’ bubble also shows finished when it mounts again」；`e2e/long-conversation.spec.ts`「shows a reply streamed earlier as finished when it mounts again」。

### 重叠的历史加载全部结束才算加载完

`isLoadingMessages` 按在途计数（`historyLoadsInFlight`），最后一个加载结束才置为 false。

- 为什么：选会话和活动同步会各发一次加载，旧请求提前清掉加载状态，第二次返回的历史会被当成实时追加而整批播入场。写这类 e2e 时 session mock 要带 `activity.latest_run`。
- 代码：`useChat.ts` 的 `historyLoadsInFlight`。
- 测试：`useChat.test.ts`「重叠的历史加载全部结束前保持加载状态：%s」；`e2e/conversation-history-loading.spec.ts`「opens an uncached conversation with a finished run without bubble entrances」。

## 7. 回复里的图片

### 图片条紧跟正文气泡，报错和重试永远在图片下方

- 代码：`MessageBubble.vue`（`assistantPreviewImages` 的图片条排在 `RunTrouble` 之前）。
- 测试：`MessageBubble.layout.test.ts`「shows a reply image with the reply, above its error, never below it」。
- 暂缓：同一条消息内图文交替的顺序不保留（只存 `images` 数组加拼接文字）；要做就改成有序内容片段，流式与历史映射一起改。
