# 设计系统

这篇讲 Mochy 前端的视觉规则：颜色、文字、几何、材质、图标、对话区的结构、组件从哪来，以及改视觉时怎么走流程。动效另见 [motion.md](./motion.md)。

规则一律以代码为准。文中的数值都从代码里抄出来；它和代码不一致时，改这篇文档，不要改代码去迁就。每条规则后面写了为什么，以及去哪里看或怎么检查。

`docs/design/README.md` 和 `docs/design/stitch-ui-blueprint.md` 只是早期参考。品牌色 `#6056F0`、`.surface/.glass` 这些工具类都已经被下面的体系取代，不要照着它们写。

## 1. 颜色：一个色相生成全部颜色

**规则：不手调颜色。** 所有颜色 token 都由 `src/shared/theme/palette.ts` 的 `derivePalette(preset, scheme)` 根据一个色相算出来。

- 为什么：整个页面应该像同一种材质被左上方的光照亮。中性色、线、填充和阴影都落在同一条"材质律"上，也就是 `C = 0.155 × (0.985 − L)`：越暗彩度越高，高光保持中性。主题色是同一种颜料的深色端，彩度统一取该色相在这个亮度下 sRGB 上限的 80%（`ACCENT_SHARE`），所以 9 个预设一样响，没有哪个更扎眼。文字（ink）的彩度固定为 `INK_C = 0.006`，接近中性。
- 预设：`ACCENT_PRESETS` 一共 9 个，默认是 `violet`（h=279）。`champagne` 固定 L 0.76、C 0.07，因为黄色只在高亮度下存在；`graphite` 完全无色相。
- 默认预设会写成静态文件 `src/assets/styles/tokens/palette-default.css`，保证首帧就有颜色。其他预设由 `src/shared/stores/preferenceStore.ts` 在运行时用 `paletteCss(preset, true)` 注入。
- 改了 `palette.ts` 以后要跑 `bun scripts/gen-palette.ts` 重新生成，不要手改生成的文件。`palette.test.ts` 会逐字节比对静态文件，同时检查对比度、ink 之间的间距、graphite 无色相等规则。

**颜色 token 按用途分组**（Tailwind 类名由 `design-tokens.css` 的 `@theme inline` 映射）：

| 组 | token / 类 | 用途 |
| --- | --- | --- |
| 材质 | `canvas` `plate` `raised` `field` | 窗口底、工作区板、输入框层、输入井 |
| 中性阶梯 | `fill-1` `fill-2` `line` `line-strong` `edge` | 悬停/选中底、分隔线、边 |
| 文字 | `ink` `ink-soft` `ink-2` `ink-3`、`tag`/`on-tag` | 见第 2 节 |
| 主题色 | `accent-color` `accent-hover` `on-accent` `mark` `accent-ink` `accent-fill-1/2` `tint-nav` | 可点、选中、焦点 |
| 状态 | `lamp-*`、`ok` `run` `warn` `danger` 及其 `-ink` `on-*` `-soft` | 见下文 |
| shadcn 角色 | `background` `foreground` `card` `popover` `primary` `muted` `border` `ring` … | 兼容层 |

shadcn 角色名是兼容层：它们由材质合成成不透明色，再输出成 HSL 三元组，所以 `hsl(var(--x) / a)` 仍然能用。新代码优先用上表前五组。尤其 `text-muted-foreground` 是旧写法（还剩约 45 处），新代码一律用 `text-ink-2` 或 `text-ink-3`。

**中性填充每进一个状态升一档。** 透明元素悬停用 `fill-1`，按下或选中用 `fill-2`。本身就是 `fill-1` 底的元素，悬停用 `fill-2`。主题色淡底同理：`accent-fill-1`（0.10）用于静止、悬停或选中，`accent-fill-2`（0.16）用于已经是淡底的元素再悬停。

- 为什么：全站的状态变化保持同一个节奏，不出现散写的透明度。
- 看哪里：`palette.ts` 里 `ACCENT_FILL` 的注释；示例见 `src/components/chat/SidebarNavBar.vue`。

**主题色只表示"可点 / 选中"**，只做点缀：开关轨道、选中态、徽章、文字链接、tab 指示、焦点 `mark`。不大面积铺色，一个界面里的强调色不超过 2 种。

- 为什么：显著性是零和的。彩色越多，每个信号越弱。
- 主按钮也不用品牌色填充。设置页主按钮 `.ms-btn-primary` 用的是前景色实底（`src/components/settings/ui/settings.css`）。

**状态色分两族**，定义在 `design-tokens.css`，和色相无关，所有预设都一样：
- 灯 `--lamp-ok/run/warn/err`：发光体，满饱和，明暗两种模式同值，`@media (color-gamut: p3)` 下推到 P3。
- 涂色 `--ok/--run/--warn/--danger`：会随底色调，各自配 `-ink`（文字用）和 `on-*`（实底上的字）。`--danger` 既表示错误，也表示删除。

为什么分两族：LED 天生就是满饱和的；涂料则要看它涂在什么底上。另外，颜色不能是唯一的编码，状态必须同时有图标或文字。

**例外：思考档位滑块。** `--thinking*` 是唯一不跟随预设色相的颜色（天蓝，最高档是深蓝到紫的渐变），写死在 `palette.ts` 的 `THINKING` 里，所以每个预设下的滑块都一样。

**深色模式不用描边，层级只靠明度**：canvas 0.16、plate 0.22、raised 0.28。深色的亮边只保留左上那一条（`--rim-light`），其余 rim 都透明；浅色模式的右下角用透光亮边（`--rim-far` 白 0.42）。主题模式有 `system / light / dark` 三种，默认 `system`（`preferenceStore.ts`）。

## 2. 文字：四档 ink 与字号档

**中性文字只用四档 ink**，按文字的用途选，不按"想要多深"选：

| 类 | 用于 | 浅 / 深 L |
| --- | --- | --- |
| `text-ink` | 内容和标题，包括对话头 | 0.23 / 0.94 |
| `text-ink-soft` | 陪着主内容的内容：回复的发送者名、选中的回答者、工具卡里显示的路径/参数/命令 | 0.405 / 0.815 |
| `text-ink-2` | 要读的次级文字：描述、行副标题、弹窗正文、会话列表摘要 | 0.46 / 0.75 |
| `text-ink-3` | 扫一眼的文字：模型 ID、时间、计数、行号、提示、占位 | 0.54 / 0.66 |

- 中性 ink 不加 alpha，也不用 opacity 调淡。opacity 只留给禁用态和未选中态。状态变化（悬停、展开）升一档 ink。语义色（danger、warn、ok、primary、thinking）有自己的 ink，不在这四档里。
- 为什么：以前有几十种灰色写法，收成 4 个 token 后，取值集中在 `palette.ts`，由测试兜底。`ink-3` 在 card/popover 上只保证 3:1，刻意低于 AA，所以只能给"扫一眼"的文字；需要读的文字至少用 `ink-2`。
- 检查：`palette.test.ts` 的 "keeps the text inks apart…" 断言 ink、ink-2、ink-3 之间 ΔL ≥ 0.08，ink-soft 和两侧 ΔL ≥ 0.05，ink-3 对比度 ≥ 3:1。`grep -rnE "text-ink(-soft|-2|-3)?/[0-9]" src` 应该为空。
- 改任何一档 ink 的取值，影响面是它的**全部**现有用法。先 `grep -rn "ink-3" src` 列出来逐个看，汇报"变淡/变深"时把这些一起算上。

**字号档**（`design-tokens.css` 的 `@theme`，字号/行高 px）：

| 类 | 值 | 角色 |
| --- | --- | --- |
| `text-label-sm` | 10/16 | 挨着图标或标题的短标签；弹层行里 12 号名字下方的状态/提示行 |
| `text-meta` | 11/16 | 基准 12 块里的辅助文字、元信息数字 |
| `text-xs` | 12/16 | caption；基准 12 块的内容 |
| `text-code` | 13/20 | 只给正文 14 旁边的等宽标识符（光学上和 14 一样大） |
| `text-sm` | 14/22 | body；基准 14 块的内容 |
| `text-base` | 16/24 | heading；整面标题 |
| `text-xl` | 20/28 | 展示字 |
| `text-2xl` | 24/32 | 展示字 |

**先定块的基准，再定块内三级。**
- 基准 14：窗格、页面、设置、列表、底部 sheet。块内标题 16/500，内容 14/400 或 500，辅助 12/400。
- 基准 12：挂在按钮上的浮层，以及回复里的从属块（工具卡、思考、提示条、运行状态）。块内标题 14/500，内容 12/400 或 500，辅助 11/400。
- 给整个界面命名的标题（设置页、浮层、弹窗、sheet、抽屉、面板）不管基准是多少，一律 16/24/500。它和正文分开，不跟着正文缩小。
- 字重 600 只留给 20/24 展示字和 Markdown 标题。
- 为什么：层级靠"拉开距离"，不靠统一变大。规则写在 `design-tokens.css` 字号段的注释里。

Markdown 标题（`src/components/chat/messageBubble/styles/md-editor.css`）：h1 = `text-2xl`，h2 = `text-xl`，h3 = `text-base`，h4–h6 = `text-sm`，字重都是 600；`p`/`li` 的行高用 `inherit`。思考区（`.reasoning-markdown-content`）整体降一档：h1–h3 用 14，其余用 12。改 md-editor 的通用规则时，记得会话地图节点也引用了这些样式。

字体：正文用自托管的 Plus Jakarta Sans Variable（`@fontsource-variable/plus-jakarta-sans`），CJK 回落到 PingFang / Noto / 雅黑；等宽字体只用一个系统栈 `--font-mono`，不加载网络字体。为什么：离线可用；只有一套等宽栈，行内代码和代码块在 Safari 下才一致。

检查：`grep -rnE "text-\[[0-9]+px\]" src` 现有 2 处，属于待收口，新代码不要再加。

## 3. 层级：让次项退后，不放大主项

一个元素看起来有多重，取决于字号 × 字重 × 对比度。要拉开两个元素的层级，就把次要的那个调浅（换低一档 ink）或调小一档，不要把主要的放大。

- 内容标注（发送者名、模型名、时间、对话头、分享导出头）挨着内容，字号和对比度都不超过 14 号正文。
- 为什么：标注常驻在屏幕上，它多醒目一分，就一直从正文那里分走一分注意力。只靠放大主项来拉层级，会让名字和标题都偏大、扎眼。
- 字号和颜色要一起改、一起给人看，不要分成两轮、互相冻结。"看久了能习惯"不算接受，要回头查是不是规则的方向错了。
- 看哪里：`design-tokens.css` 字号段注释的最后一句（"step the quieter one back … never enlarge the main one"）。

## 4. 几何：圆角、间距、外壳

**圆角走 4px 网格，一个类对应一个值**（`design-tokens.css`）：

| 类 | px | 用于 |
| --- | --- | --- |
| `rounded-sm` | 4 | 标签、勾选框、代码 chip |
| `rounded-md` / `rounded` | 8 | 按钮、输入框、菜单项、列表行 |
| `rounded-lg` | 12 | 卡片、工具卡、气泡、浮层 |
| `rounded-xl` | 16 | 面板、输入区、对话框 |
| `rounded-2xl` | 20 | 工作区底板 |
| `rounded-full` | — | 只给开关、头像、状态点 |

嵌套圆角 = 外圆角 − 内缩，这样内外两层同心。

**间距用 4 的倍数**，优先用 Tailwind 默认刻度（`gap-1` = 4px）。现状有偏离：`gap-[5px]`、`gap: 5px`、`gap: 3px` 出现在输入框模型药丸、会话行、等待三点、侧栏这几处，可以用 `grep -rnE "gap-\[[0-9.]+px\]|gap: ?[35]px" src` 查到。它们是改到时顺手收口的对象，新代码不要照着写。

**外壳：**
- `--shell-edge` 是窗格到窗口边的距离：移动端 12px，≥768px 时 8px。`--shell-seam` 是两个窗格之间的缝：12px。桌面端的 px 常量在 `src/shared/theme/shell.ts`（`SHELL_EDGE`、`SHELL_SEAM`、`RAIL_WIDTH = 40`），**两处要同步改**。
- 移动端底栏的留白：滚动区底部留 `--mobile-nav-clearance`（5.75rem），贴底页脚留 `--mobile-nav-footer-clearance`（4.75rem）。
- 触控目标 44px（`w-11 h-11`）。聊天标题栏高 48px（`h-12`）。为什么：44px 是指尖的物理尺寸，再加高只是冗余。

## 5. 材质与玻璃

材质只有一种，分三层（`src/assets/styles/utilities/workspace-material.css`）：

| 类 | 是什么 | 模糊 |
| --- | --- | --- |
| `.workspace-material` | plate，工作区窗格 | 有 |
| `.workspace-raised` | 输入框所在的层，`--raised` 近乎不透明（浅 0.88 / 深 0.94） | **无** |
| `.workspace-popover` | 菜单、弹窗、移动端浮动 tab bar | 有 |

- 玻璃是磨砂，不做透明亚克力：`--glass-filter: blur(18px) saturate(1.4)`，模糊半径是固定像素。底上叠一层很淡的 dither 纹理（`material-dither.svg`），用来盖住渐变色带。
- 边缘是一条在 135° 方向受光的连续 1px 亮边，加 2px 内高光，画在 `::after` 上，不用原生 `border`。为什么：原生 border 会把亮边往里推，圆角窗格上会露出第二条轮廓。贴在表面上的小控件用 `.material-rim`，借用同样的高光和倒角。
- 窗口的光只打在 body 上，所以每个窗格透过玻璃看到的是同一个被照亮的场景。

**带滤镜的祖先会变成 backdrop root**：祖先上有 `backdrop-filter`、`filter`、`opacity < 1`、`mask` 或 `clip-path` 时，它内部的玻璃只能模糊这个祖先自己画出来的内容。由此推出下面几条：

- `.workspace-raised` 不加模糊。否则它托着的弹出菜单只糊得到输入框本身，后面的消息会清晰地透出来。回归测试：`e2e/composer-popover-glass.spec.ts`。
- 内部还要放玻璃的容器，自己不带 `backdrop-filter`，而是加 `workspace-material-under`，把玻璃放到 `::before` 上（`isolation: isolate`，`z-index: -1`）。
- `.text-glass`（压在滚动消息上的一行字）要淡入淡出时，改 `--text-glass-opacity` / `--text-glass-fade`，不要在宿主上写 `opacity`、`mask` 或 `filter`。要调它某个直接子元素的透明度，写到更内层的元素上（透明度会相乘），因为 `.text-glass > *` 的规则会盖掉你写的值。回归测试：`e2e/run-activity-fade.spec.ts`。
- 名字过长时用 mask 做尾部渐隐，不用省略号。mask 加在内层的名字元素上，不加在玻璃宿主上。
- 已经有 isolation 加模糊 `::before` 底层的元素，不要再加 `backdrop-blur`。

**写法约束：**
- `-webkit-backdrop-filter` 必须写在 `backdrop-filter` 前面。为什么：生产压缩只保留一对属性里的后一条，顺序反了，Chrome 就读不到。检查：`src/test/architecture.test.ts` 的 "backdrop-filter pairs" 会扫全部 css 和 vue。
- 不要把 `backdrop-filter` 写进 Tailwind 的 `@utility`，要写在普通规则里（成对写）。为什么：前缀会在构建时丢掉，dev 下看不出来（待核实：以当前 Tailwind 版本的构建产物为准，可以用 `grep -roE "[^-]backdrop-filter:" dist/assets/*.css` 检查）。
- 叠在画布上的透明度要分主题，不要硬编码。例如弹窗遮罩是 `--dialog-backdrop` / `--dialog-backdrop-op`（浅 0.22，深 0.45），标题栏羽化层是 `--chip-feather-op`（浅 0.7，深 0.28，在 `ChatCard.vue`）。亮色下发灰时，先调遮罩的深浅，再动玻璃。
- 聊天标题栏的毛玻璃只有一层：整条 `.chat-header-backdrop`，用的是在 `:root` 解析的 `--header-glass`。标题栏里的控件（`header-chip`）不自带底。
- `prefers-reduced-transparency` 或 `forced-colors` 下，`.text-glass` 退回实底。

**阴影**（`--elev-*` 由 `palette.ts` 生成，带预设色相的色调）：`shadow-0` 是发丝级的抬起，`shadow-1` 是面板，`shadow-2` 是浮层，`shadow-bubble` 是气泡，介于接触阴影和抬起层之间。另外还有 `--elev-contact`（贴在表面上、不离开表面的东西）、`--elev-well`（下沉的滑槽）、`--elev-peek`（移动端 sheet 压在列表上时向左投的影）。`html.no-shadow` 会关掉 `shadow-*` 类（`custom-utilities.css`）。

各浏览器在模糊、backdrop root、导出截图上的具体行为，见 [docs/knowledge/webkit.md](./knowledge/webkit.md) 和 [docs/knowledge/chrome.md](./knowledge/chrome.md)。

## 6. 图标

**规则：界面图标一律从 `@/shared/icons` 导入，不在业务组件里直接 import 图标库。** 这个模块负责选用哪一套图形，导出名保持稳定（`Search`、`X`、`Send`…），调用方只决定尺寸和状态。规则写在 `src/shared/icons/README.md`。

- **默认用 Hugeicons free Stroke Rounded**，原生描边 1.5。新图标先去 `@hugeicons/core-free-icons` 里找，用 `createHugeIcon(name, icon, filledIcon?)` 包一层，再从 `index.ts` 导出。
- **现状里有两处例外，是已经定下的选择，不要"统一"掉它们：**
  - 发送按钮 `Send`：Phosphor `paper-plane-tilt`，固定 Regular 字重（`SendIcon.vue`）。整个仓库里 `@phosphor-icons/vue` **只在这一个文件里用到**，`icons.test.ts` 会断言它渲染出 `data-icon-library="phosphor"`。新图标不要从 Phosphor 取。
  - 会话图标 `MessageSquare` / `MessageCircle`：MingCute `chat-1-line`，在 `ConversationIcon.vue` 里本地改成 24px 坐标、描边 1.5。
- 不用 Lucide。md-editor 默认会往代码块和 mermaid 里注入 Lucide 图标，所以每个 `MdPreview` 都要传 `markdownIcons`（`src/shared/icons/markdownIcons.ts`）替换掉。`icons.test.ts` 的 "exports no Lucide icon" 守着这一条。
- Agent 用手绘的 `AgentSymbol` 画，不用通用的机器人图标。AgentSymbol、头像、行内状态 SVG、品牌图形归它们各自的组件管，不走默认库。
- 已知的直接 import：`ConversationMapPointer.vue` 直接从 `@hugeicons/core-free-icons` 取了 `Cursor02Icon`。检查：`grep -rln "@hugeicons\|@phosphor-icons" src`，正常情况下只应出现在 `src/shared/icons/` 里。
- 第三方图标的许可证和本地改动记录在 `public/third-party-icons.txt`。新引入或改动一个第三方图形时，同步更新这个文件。
- 图标和文字并排时，图标的视觉尺寸不比文字小，比如 12 号字配 14px 图标。
- 换任何带方向的图标之前，先看 SVG 的几何。例如 Hugeicons 的 Pin 自带 45° 斜放，置顶动画是在内层把它转正（`ConversationSidebarItem.vue` 里的 `rotate: -45deg`）。只换 import 会让关键帧的方向错掉。

## 7. 对话区：按真人 IM 呈现

对话区的参照物是微信和 iMessage，不是 IDE、DevTools 的时间线或面板。气泡、工具卡、思考过程、气泡阴影，以及消息里模型/用量的现有结构**默认不动**。做视觉统一时，它们只跟着 token 换颜色和圆角。把工具卡改成统一表头、把思考过程改成步骤时间线的提案都被否决过。

结构约束（每条都对应现有代码）：

- **气泡**：`MessageBubble.vue` 的 `BUBBLE_BASE_CLASS` 是 `px-4 py-2 text-sm shadow-bubble`。圆角是 `rounded-lg` 加尾角 `-sm`：AI 气泡的尾角在左上（`rounded-tl-sm`），用户气泡在右下（`rounded-br-sm`）。底色写 `--bubble-fill`，不直接写 `background`，这样边色能跟着走：AI 是 `fill-1`，用户是 `tint-bubble`（`message-bubble-surface.css`）。
- **居中 = 系统发生的事**：时间分隔居中，在首条内容、跨日或超过五分钟没有实质内容后出现；署名单独按身份和执行连续性判断，详见 [时间与署名规则](behavior/chat-labels.md)。系统注入的消息显示成居中的提示药丸（`SystemNoticePill.vue`）。位置本身就是语义。
- **操作进菜单**：PC 上右键、手机上长按唤出菜单（`src/components/chat/messageMenu/`）。气泡下面不放复制、重试、编辑按钮。菜单键盘可达。链接和代码块选区保留原生菜单。
- **渠道重试、切换、报错** 显示在回复下方的同一行，不另起系统卡片。独立卡片只留给需要填表单的情况（缺 key、没配渠道）。
- **工具卡默认收成一行**。收起后仍需要能点的操作（例如打开子会话）放在卡片头部，不放在详情里。
- **AI 回复的图片条** 放在回复组内，紧跟正文气泡；报错和重试永远在图片下方。
- **输入框的模型选择器下面不放文字**。发送受阻的提示叠在选择器上：加载中是毛玻璃加转圈，失败是淡红毛玻璃加重试图标，没有可用模型时显示 `--`。不加文字行，也不加常驻横幅。
- **连接状态和 Agent 状态分开表达**。Agent 状态条里不写"重连"。离线横幅只在设备离线时出现。

## 8. 组件方案

**已定方案：**

1. **token 和视觉完全自定义。** 颜色、字号、圆角、材质、阴影全部来自上面几节，不引入任何组件库的主题。
2. **交互原语按需从 shadcn-vue 取。** shadcn-vue 底层是 Reka UI 的无样式原语；我们把源码复制进仓库，之后归我们所有、由我们维护。**新的交互原语一律从它起步**，比如 Dialog、Popover、DropdownMenu、Select、Tabs、Tooltip。为什么：焦点管理、焦点陷阱、ARIA、键盘导航、外部点击和 Esc 这些行为很难写对，Reka 已经写好；视觉则完全由我们的 token 决定。复制进来以后，把 shadcn 默认的类名换成我们的材质和 ink token，例如浮层用 `workspace-popover`，文字用 `text-ink*`，不用 `bg-popover text-muted-foreground`。
3. **已有的手写组件不主动迁移。** 只有在它被改到、并且 Reka 能补上它缺的能力时，才迁移过去。不为迁移而迁移。
4. **为 iOS 专门调过的交互保持现状**，典型的是消息长按菜单：长按时长、按压下沉、轻点最短下压时间、触屏宫格定位都是逐项调定的，不换成 Reka 的 ContextMenu。
5. **进出场动效由我们自己驱动。** 接入 Reka 组件时，用 `forceMount` 让内容常驻，开合交给我们的 spring/rAF 动效（见 [motion.md](./motion.md)）。不用它基于 `data-state` 的 CSS 动画。为什么：我们的动效要求可打断、能带着速度续接，CSS 的 `data-state` 动画做不到。

**现状**（以代码为准）：

- 只有 shadcn 风格的角色名 token（第 1 节）和 `cn()`（`src/shared/lib/utils.ts`，即 `twMerge(clsx(...))`）。合并 class 统一用 `cn()`。
- 没有 `components.json`，`package.json` 里没装 `reka-ui`。第一个从 shadcn-vue 引入的原语要一并定下放在哪个目录（待定，建议放 `src/shared/ui/`），并补上 `reka-ui` 依赖。
- `src/shared/ui/` 现有的是动效容器：`Collapse.vue`（展开/收起）、`MotionList.vue`（列表进出场和移动）、`useFollowHeight.ts`。
- 手写的交互组件：
  - `src/components/chat/BaseDialog.vue`：Teleport 加 `role="dialog"/"alertdialog"`、Tab 焦点陷阱、Esc 关闭，移动端从底部弹出。设置页的各个 Sheet（`ModelPickerSheet`、`ChannelIdSheet`、`OwnModelsSheet`、`BindingSheet`、`FormatSheet`）都建立在它之上。`ConfirmDialog.vue` 加 `confirm.ts` 替代了浏览器的 `confirm()`。
  - `src/components/chat/messageMenu/`：`MessageMenu`、`MessageMenuHandle`、`useMessageMenuTrigger`（长按、下沉）。
  - 开关：`.ui-switch`（`src/assets/styles/utilities/switch.css`），是一个 36×20 的 CSS 开关，用在 `<button role="switch" :aria-checked>` 上，状态从 `aria-checked` 读出来。
  - roving 焦点：`src/components/settings/ui/roving.ts` 的 `rovingKey`，给 radio group / listbox 用（一个 tab stop，方向键移动，Home/End 到两端）。
- 没有 Button / IconButton 原语，仓库里有约 320 个裸 `<button>`。要不要建、怎么建，属于按需引入的范围，不在这篇里预设。

## 9. 改视觉的流程

1. **只改点名项。** 视觉改动只改被点名的那一项，以及由它必然推出的部分。你觉得"顺便也该调"的，比如加字重、缩图标、换颜色，先写成建议提出来，得到同意后再做，不要混进同一版。为什么：变化稍大的地方，看的人就得费力分辨是"没看习惯"还是"真的不对"。
2. **先读线上源码，再列删改。** 要替换或统一一个线上已有的效果之前，先读它的实现（比如 `workspace-material.css`），把每个组成部分列出来，逐项标明保留、改动还是删除。说"线上没有某效果"之前先查源码。对比里必须包含线上原状，不能只拿新方案的几个版本互相比。
3. **看过的原型就是基线。** 正式实现和最后一次被看过的原型之间的任何差异（文案、状态、视觉、流程）都要逐条列出，不要用"小细节"一笔带过。
4. **对比用单项局部静态图加闪切。** 每处改动单独做一张卡片：截目标元素和周边少量上下文的静态图，浅色、深色各一行，左边改前、右边改后，并提供原地闪切。整页场景对比只能作为第二入口。为什么：整页里混着十几处变化，看的人分不清是哪一处让他不舒服，而且现场加载很慢。
5. **字号和颜色一起改、一起给人看**（第 3 节）。提交时把颜色改动单独放一个 commit，方便回退。
6. **改 token 取值就要算全影响面**：`grep` 出这个 token 的全部用法，并写进汇报。
7. 提交前跑 `bun run format:check`、`bun run lint`、`bun run type-check`。

## 10. 现状偏离（改到时收口，新代码别照抄）

- `text-muted-foreground` 约 45 处，应该换成 `text-ink-2` / `text-ink-3`。
- 不在网格上的圆角：`rounded-[3px]`、`rounded-[6px]`、`rounded-[14px]` 共 5 处（`grep -rnE "rounded-\[[0-9]+px\]" src`）。
- 不是 4 的倍数的间距（见第 4 节）。
- 设置页 `ConfirmDialog` 的危险按钮用的是淡红 `.ms-btn-danger`（`danger-soft` 底），而其他几处确认按钮（`CloudSpaceSidebar.vue`、`DevicesView.vue`）用实心 `bg-danger`。"入口用淡红、确认用实心红"这条规则在设置页没有统一（待核实：以哪种为准）。
