# 滚动

本篇管消息列表的滚动：贴底跟随、用户意图、回到底部按钮、虚拟化和读者上方的尺寸变化。跟随的动效（临界阻尼、行展开走合成器）见 [../motion.md](../motion.md) 第 4 节"出现与列表"。流式内容怎样上屏见 [streaming.md](streaming.md)。

## 1. 贴底与用户意图

### 用户意图只认真实输入，不从 scroll 事件推断

能让读者离开或回到"跟随"的只有：wheel、touchmove（touchstart 不算，手指按住不动不算）、滚动类按键（方向键、PageUp/PageDown、Home/End、空格）与 Tab、在滚动容器本身上按下（滚动条）、鼠标按住拖动超过 4px（拖选文字拖出边界）。点消息内容不算；输入框里的按键、聚焦按钮上的空格、Ctrl+滚轮（捏合缩放）都不算。没有输入的 scroll 事件：生成中一律写回底部；静止时只有已贴底且在阈值内才写回，远跳（如页内查找）才脱离；布局造成的 scroll 事件永远不会把读历史的人重新吸回底部。

- 为什么：工具完成后缩回、下一个工具再长高，同一帧内浏览器把 scrollTop 钳在底部上方，和手动上滑一模一样；按 scroll 事件判断会让跟随就此丢失（实测最终离底一千多像素），也会把停在阈值内阅读的人静默拉回底部。Safari 26 及以前没有 `overflow-anchor`，问题更重（见 [../knowledge/webkit.md](../knowledge/webkit.md)「Safari 26 及以前没有 `overflow-anchor`」）。
- 代码：`src/components/chat/messageBubble/useStickToBottom.ts` 的 `useStickToBottom`（`handleScroll`、`interrupt`、`isLayoutClamp`）。
- 测试：`useStickToBottom.test.ts`「keeps following through unmatched layout scroll events during a run」「a layout scroll event never re-attaches a reader near the bottom」「a click on message content does not pause following」「a resting finger is not a scroll; a pan and its momentum are」「only scrolling keys count as input」「at rest, a layout event near the bottom keeps the pin; a far jump detaches」；`e2e/long-conversation.spec.ts`「follows a streaming reply at the bottom of a long conversation」。

### 上移即脱离，回到底部附近才重新吸附

用户手势往上就脱离跟随，阈值内也算；往下滚到离底 `REATTACH_SLACK`（48px）以内或到底才重新吸附。脱离后保持脱离，直到读者自己滚回底部或显式回到底部（按钮、切会话）。判断"在底部附近"的阈值桌面 200px、手机 400px（`DESKTOP_THRESHOLD`、`MOBILE_THRESHOLD`）。

- 为什么：滚下来追一条正在长的尾巴时，落点是本帧增长之前的底部，要留约两行的余量才算到达。
- 代码：`useStickToBottom.ts` 的 `REATTACH_SLACK`、`computeAtBottom`。
- 测试：`useStickToBottom.test.ts`「a wheel scroll-up inside the near-bottom threshold detaches for good」「scrolling down onto a growing tail re-attaches within a small slack」「a scroll-up gesture with growth landing mid-gesture stays detached」「forceToBottom re-attaches a detached reader」。

### 只跟随长高，不跟随缩短；下面有三点时不跟随

内容长高时滚动立即落到底，内容画在原处再逐帧跟上，落后不超过最后一行下方的空间（`followRoom`）；块折叠变矮时不跟，它下面的东西保持不动。等待三点或停顿三点在内容下方时不做跟随动画。减少动效时不动。

- 为什么：缩也跟会把折叠块下方的内容一起带走；带着三点整块平移，三点会随每一行落地上下跳。
- 代码：`useStickToBottom.ts`（`followMove`、`followsGrowth` 选项）；`src/components/chat/ChatCard.vue` 传入的 `followRoom`、`followsGrowth`、`followRows`。
- 测试：`useStickToBottom.test.ts`「lands the scroll at once and carries the content up from where it was」「never trails growth by more than the room under the last line」「does not follow a shrink: what is below a folding block stays put」「keeps what stands below the growth still: no trailing while the dots show」「follows what rose on screen, not a row above the viewport settling its size」。

### 回复中到达的图片：解码后再落位，槽位在原地展开，像素不进输入框下方

回复进行中到达的图片（纯画图、多模态回复、Agent 的 `generate_image` 卡片）先在后台取完并解码，拿到真实尺寸后才放进去；在此之前，出过占位格的地方占位格留在原位（运行先结束也不收），没有占位格的（多模态）不显示，后面的图也不越过它；多模态的图 1.5 秒还没解码好就照常边加载边显示。图片区的高度只有一个写入者：整行一次打开时（新的纯画图行、自成一行的工具卡）图片区从 0 展开，外层行只搬运头像那一行；之后的变化（第二张图、占位格换成另一比例的图）都在原地沿 layout 弹簧过渡。图片区所在的行自己在展开时（工具卡进入已有气泡、多模态的图片条出现）由那一行的展开唯一负责，并在纵向裁剪。工具参数传完时，如果外层气泡还在变高，就继续跟随里面的图片和详情，等高度稳定再交回自然布局。历史图仍用原生懒加载。浏览器读到图片尺寸后，透明图片仍留在 48px 占位格里，加载完成时先保住外壳高度，再让图片按原动效展开。截图分享的离屏副本在测量前加载图片，直接使用最终高度和不透明度，避免 JPG 里只剩占位框或淡入一半的图片。见 `exportConversationImage.ts`、`ChatCard.vue` 和 `e2e/share-image.spec.ts`。

- 为什么：图在字节到达前排版，会先按 48px 小框出现再一帧跳到真实高度；占位格在运行结束时收起、图片还没加载，会先塌 194px 再弹回；新行带着 250px 的图一次打开时，整块会先压在输入框玻璃下停两帧。贴底时这些都表现为画面卡一下、图片短暂越过安全区。
- 代码：`src/components/chat/image/liveImagePreload.ts`；`ChatImages.vue` 的到达判定与跟随（`useFollowHeight` 的 `opens`）；`useFlowEnterMotion.ts` 对 `data-flow-clip="y"` 的纵向裁剪和 `data-flow-entering` 标记。
- 测试：`liveImagePreload.test.ts`；`ChatImages.test.ts`「pictures arriving while the reply is made」一组；`useMessageBubbleEffects.test.ts`「keeps the bottom pin across measuring the natural height」；`useFollowHeight.test.ts`；`useFlowEnterMotion.test.ts`「clips a picture below while its row opens」。

### 显式回到底部要等内容高度稳定

`forceToBottom`（打开会话、切会话、点按钮）先写一次，再在接下来几帧里持续贴底，直到 scrollHeight 不再增长（最多 `SETTLE_MAX_FRAMES` 帧）；中途用户滚走就停。

- 为什么：调用时最终高度还不知道（Markdown 解析、标题行盒、新气泡要晚一两帧才排好），只写一次会让最后一行被切掉一半。
- 代码：`useStickToBottom.ts` 的 `forceToBottom`。
- 测试：`useStickToBottom.test.ts`「settles: re-pins to the bottom as content height grows over frames」「settle aborts if the user scrolls away mid-follow」。

### 首屏无法滚动时，按页补齐更早的历史

有更早消息但列表无法滚动时，自动向前加载一页。每次补入更早的消息后再看列表能否滚动，直到能滚动或历史已取完。连续多页工具调用可能合成一个气泡，所以按合并前的首条消息判断进展。请求失败或没有新增消息时停止，不自动重试。

- 代码和测试见 `useUpwardHistoryPagination.ts`、`useUpwardHistoryPagination.test.ts`。

## 2. 回到底部按钮

### 触控和笔在 pointerup 上触发，并跳过同一次按压随后的 click

鼠标照常走 click；键盘激活（`event.detail === 0`）总是触发。不要改成 touchend 上 `preventDefault`。

- 为什么：列表惯性滑动时虚拟列表在顶部挂载新行，iOS 会把这次点按只派发成 mouseover，没有 click，按钮像"躲手"。click 被吞后残留的标记不能吞掉下一次键盘激活。touchend 上 `preventDefault` 会改变 iOS 的焦点和键盘行为。见 [../knowledge/ios.md](../knowledge/ios.md)「按下期间页面插入节点，这次点按只派发 mouseover」。
- 代码：`src/components/chat/BackToBottomButton.vue`（`release`、`click`）。
- 测试：`BackToBottomButton.test.ts`「activates a touch tap whose click iOS dropped」「activates a touch tap once when its click does come」「ignores a touch lifted off the button」「activates a keyboard click after a touch tap %s」。

### 惯性中回到底部要先丢掉剩余惯性；"在惯性中"看最后一次输入，不看计时

最后一次滚动输入是触控拖动（pan）就算在惯性中（`flinging`），任何别的输入或手指碰到列表时清掉。回到底部时若在惯性中，把滚动容器的 `overflowY` 设成 hidden 跨过一个渲染帧再恢复。只对触控惯性这样做。

- 为什么：iOS 惯性中写 scrollTop 停不住滚动，下一帧又被原生减速曲线覆盖，最终停在离底很远处（见 [../knowledge/ios.md](../knowledge/ios.md)「惯性滚动中写 `scrollTop` 停不住滚动」）。用 150ms 空闲计时判断惯性，主线程忙时计时先到，丢惯性那一步被跳过。代价：带经典滚动条的触屏电脑在甩动后很久才点按钮时，滚动条让出一帧。
- 代码：`useStickToBottom.ts` 的 `stopMomentum`、`flinging`、`releaseTouch`。
- 测试：`useStickToBottom.test.ts`「returning to the bottom mid-fling drops the leftover momentum and lands there」「drops a fling once: a second return leaves scrolling enabled」「drops a fling that has sent no scroll event for a long while」。

### 按钮状态的优先级：等你回应 > 已完成 > 新气泡数

运行在等用户回答时，按钮显示"等待你回应"，压过新气泡计数和完成状态。打开一个会话、落在底部时按钮不出现。

- 代码：`BackToBottomButton.vue` 的 `state`、`label`；`ChatCard.vue` 里的 `BackToBottomButton` 用法。
- 测试：`BackToBottomButton.test.ts`「puts waiting above new bubbles and completion」；`src/components/chat/ChatCard.backToBottom.test.ts`「never renders the button while an overflowing conversation opens at the bottom」「tells a reader scrolled into history that a reply is pending」。

## 3. 虚拟化与读者上方的尺寸变化

### 只挂载视口上下 1.5 屏的行，几类行始终挂载

第一帧只挂载视口里的行，之后才扩到上下各 1.5 屏。始终挂载：最后一行、入场中的行、打字机还在写的行、有待答提问的行、正在编辑的行。行高按消息 id 记下，作为之后的估计；短于一屏的会话全部渲染。

- 为什么：入场动画和排队交接跑在已挂载的元素上，卸载会打断；待答提问卸载会让服务端以为没人在看。按 id 记高度，历史重载换了消息对象后列表长度也不会在读者眼前变化。
- 代码：`ChatCard.vue` 的 `pinnedRowIndexes`、`withPinnedRows`、`overscanViewports`、`measuredHeights`、`measureRowSize`。
- 测试：`src/components/chat/ChatCard.virtual.test.ts`「opens on the rows on screen, then mounts the rows around them as history, after the first frame」「keeps an open question mounted wherever the reader scrolls」「keeps a row that is still typing out mounted until it settles」「renders every row of a conversation shorter than the viewport, which never scrolls」；`e2e/long-conversation.spec.ts`「scrolls a 400-message conversation through virtualized rows」（桌面和 iPhone UA 各一份）。

### 读者上方的尺寸变化先存进顶部占位，滚动停下才写进 scrollTop

关掉虚拟库自带的滚动补偿。上方行的尺寸变化存进顶部占位（`scrollMargin = contentOffset - held`），滚动空闲（手指抬起、惯性结束）后一次交给 scrollTop；同一个 patch 内的多次交接合并成一次写；占位放不下的（到了历史开头）立即写。

- 为什么：TanStack Virtual 在 iOS UA 下滚动和触摸期间不写补偿、等停下才补，上滑时新挂载行的估算误差直接表现为内容跳动（见 [../knowledge/libraries.md](../knowledge/libraries.md)「iOS UA 下，滚动和触摸期间不写滚动补偿，等滚动停下才补」）。验证这类改动必须带 iPhone UA 跑，桌面 UA 走不到这条分支。
- 代码：`src/components/chat/useHeldScrollOffset.ts` 的 `useHeldScrollOffset`；`ChatCard.vue` 的 `holdAboveReader`、`shouldAdjustScrollPositionOnItemSizeChange`。
- 测试：`useHeldScrollOffset.test.ts`「holds a change above the reader in the spacer while scrolling, not in scrollTop」「waits for the finger to lift, then for its momentum」「adds up hand-overs made before one patch」「moves into scrollTop at once what the spacer cannot hold (the start of history)」。

### 行实测变矮导致列表变短时，在源头保住贴底，不在滚动层把读者拉回

行高保留小数，列表用来防止临时塌陷的最小高度在合计后向下取整。这样展开时不会把外层容器额外撑高，收起时也不用为不足一像素的变化反复改最小高度。每次 flush 在测量行之前取一次底部锚点（`captureBottomAnchor`），patch 后恢复。不要把"没有输入、小于一屏的跳动"一律拉回底部。

- 为什么：行实测高度小于估计时列表真的变短，测量时的强制布局会先把贴底的 scrollTop 钳上去，scroll 事件读起来像读者离开。反过来，在滚动层一律拉回会破坏页内查找和 `scrollIntoView`。
- 代码：`ChatCard.vue` 的 `measureRowSize`、`holdBottomAcrossPatch`、`takeBottomHold`；`useStickToBottom.ts` 的 `captureBottomAnchor`。
- 测试：`useStickToBottom.test.ts`「restores bottom before paint after measuring a collapsed tool, without pausing following」「at rest, an input-less jump within one screen but past the threshold detaches」。`holdBottomAcrossPatch` 本身无单独单测，由 `e2e/long-conversation.spec.ts`「follows a streaming reply at the bottom of a long conversation」间接守着。
