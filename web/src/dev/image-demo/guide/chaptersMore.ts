import { ROUTES, fault, open, type GuideChapter } from './types'

export const moreChapters: GuideChapter[] = [
  {
    id: 'tools',
    title: 'Agent 画图工具卡',
    items: [
      {
        id: 'tool-gen-card',
        name: 'generate_image 卡片',
        change:
          'main 上没有这个工具，未知工具只是一张原始数据卡。现在卡片头是图片图标和「生成图片」，后面跟模型名（运行中先显示提示词）；运行中下面是占位格；完成后图片放在详情外面，收起详情也看得到。详情里有「提示词」「参数」「模型改写提示词」，带参考图的调用还有「参考图」。',
        steps: [
          '打开「Agent 画图工具」，找「生成图片」卡片。',
          '点卡片里的图：大图顶部写「原图 · 模型名 · 参数」。',
          '点卡片头的展开按钮看详情：提示词、参数、模型改写提示词（这次调用没带参考图；「参考图」一块见本章最后一项）。',
          '再点「查看原始数据」看原始参数和回执。',
        ],
        actions: [open(ROUTES.agent)],
      },
      {
        id: 'tool-read-attachment',
        name: 'Read 读对话里的图',
        change:
          '模型检查生成的图时用 Read 读它的 attachment:/ 引用，卡片和读文件的 Read 一样，文件名处显示完整引用（attachment:/…），完成后下面有缩略图；点开大图顶部写「视觉缩放预览（≤2000px / 512KB）」。悬停文件名不弹文本预览。',
        steps: [
          '在「Agent 画图工具」里找读 attachment:/… 的 Read 卡片。',
          '点缩略图：看大图顶部的「视觉缩放预览」。',
        ],
        actions: [open(ROUTES.agent)],
      },
      {
        id: 'tool-read',
        name: 'Read 读图的缩略图',
        change:
          'main 上 Read 图片的缩略图不能点，签名失败的直接消失。现在缩略图是按钮，点开大图（视觉缩放预览）；过期的显示 80×80「已过期」小方块，点开进入查看器的过期状态。',
        steps: [
          '在「Agent 画图工具」里找「读取文件 sketch.png」卡片，点缩略图打开大图。',
          '过期的样子：点上方「重新开始」后再打开，这张缩略图是「已过期」小方块（第 5 章「查看器里的过期图」）。',
        ],
        actions: [open(ROUTES.agent)],
      },
      {
        id: 'tool-pick-model',
        name: '失败卡片上的「选择画图模型」',
        change:
          'main 上失败只有红字。现在因为没选画图模型而失败时，红框里多一个「选择画图模型」按钮，点了打开会话面板并停在「能力」：平铺布局进入「能力」页，抽屉布局展开「能力」一节。它不会替你打开画图开关。',
        steps: [
          '在「Agent 画图工具」里找失败的「生成图片」卡片，点红框里的「选择画图模型」。',
          '会话面板停在「能力」：打开「画图」开关，点「画图模型 · 未选择」选一个模型。',
        ],
        note: '按服务端错误原文判断：没配画图模型、所选模型不可用或没有渠道、模型不收参考图时出现；模型自己出错（上游失败、内容审核、次数上限）不出现，可以把「下一次生成」切到「失败」再现场跑一次看。',
        actions: [open(ROUTES.agent)],
      },
      {
        id: 'tool-live',
        name: '现场跑一次 Agent 画图',
        change:
          '整条链路：Agent 模式选好画图模型后，请求的 agent 里带 image_model（和 model 并列，不在 inline 里）；模型调用 generate_image，卡片先出占位格再出图；用户附了图时，调用带上参考图。',
        steps: [
          '打开「对话列表」，点「新建对话」（+）。新对话沿用上次的模式和回答者；是 Chat 模式就点「切换为 Agent」。',
          '点对话头的「会话面板」，进入「能力」，打开「画图」（已开就跳过），「画图模型」选 GPT Image，再关掉面板（平铺布局要按两次 Esc：第一次回到首页）。',
          '附一张图，写「画一座山间湖泊并看一下」发送。',
          '「生成图片」卡片从占位格变成图片；展开卡片详情，多一块「参考图」。',
          '展开「请求记录」里的 POST /api/trees：高亮的 image_model。',
        ],
        actions: [open(ROUTES.list)],
      },
    ],
  },
  {
    id: 'queue',
    title: '运行中排队（立即发送置灰、独立运行项、冻结设置行）',
    items: [
      {
        id: 'queue-veil',
        name: '画图运行中「立即发送」置灰',
        change:
          'main 上排队项只在发送中才禁用「立即发送」。现在纯画图运行期间，排队项的闪电按钮原地置灰，悬停写「生图运行中途无法送达，本轮结束后发送」；运行结束后恢复。服务端会把这时排进来的消息都改成「本轮结束后发送」。',
        steps: [
          '把「下一次生成」切到「慢速 15 秒」，用 GPT Image 发一条描述。',
          '趁着在画，把模型切到 Claude Sonnet 再发一句：它进入输入框上方的虚线框「还没发出 · 运行中排队」。',
          '这一项的闪电按钮是灰的，悬停读原因；标签写「本轮结束后发送」。',
          '这轮画完后，这一项随即作为下一轮发出；闪电按钮恢复可点只有不到一秒，几乎看不到。',
        ],
        note: '原因只在悬停提示里，触屏用户只看到一个变灰的按钮。这期间「本轮结束后发送」开关仍可点，点了标签变成「下一步送达」，但画图运行其实没有下一步。',
        actions: [open(ROUTES.draw), fault('slow')],
      },
      {
        id: 'queue-isolated',
        name: '画图消息单独运行',
        change:
          'main 上没有。运行中再用纯画图模型发消息，这条会单独排在本轮之后运行：闪电和「本轮结束后发送」开关都原地置灰，悬停写「生图消息单独运行，本轮结束后发送」，只能撤回。',
        steps: [
          '设「慢速 15 秒」，用 GPT Image 发一条。',
          '趁着在画，保持 GPT Image 再发一条：排队项两个按钮都灰着，只有撤回可点。',
          '展开「请求记录」里这条 POST …/messages：高亮的 queue: true 和 deliver: run_end。',
        ],
        actions: [open(ROUTES.draw), fault('slow')],
      },
      {
        id: 'queue-meta',
        name: '排队项下的冻结设置行',
        change:
          'main 上没有。每个排队项下多一行小字，写排队时选的模型和画图参数，如「GPT Image · 16:9 · high · 透明 · 2张」；文字模型只写模型名，如「Claude Sonnet」。这一轮就按这些设置跑。',
        steps: [
          '按前两项排两条：一条 Claude Sonnet，一条带参数的 GPT Image。',
          '看两条排队项下面的小字。',
        ],
        actions: [open(ROUTES.draw), fault('slow')],
      },
      {
        id: 'queue-withdraw',
        name: '撤回带图的排队项',
        change:
          '撤回后文字和图片全部回到输入框（按 4 张算空间）；当前模型收不下时出现上限提示、发送键置灰，换个收图的模型就能原样发出。',
        steps: [
          '设「慢速 15 秒」，用 GPT Image 发一条。',
          '趁着在画，附一张图、写一句话发出，进入排队。',
          '点这一项的撤回按钮：文字和图回到输入框。',
          '换 Imagen：红字提示且发送键灰着；换回 GPT Image：可以发。',
        ],
        note: '撤回不会恢复排队时冻结的模型和参数，输入框保持当前选择。',
        actions: [open(ROUTES.draw), fault('slow')],
      },
    ],
  },
  {
    id: 'usage',
    title: '用量与上下文',
    items: [
      {
        id: 'usage-footnote',
        name: '输入框上方的上下文脚注',
        change:
          'main 上总取最近一轮的 token，画一张图就把上下文刷成个位数、清掉警告色。现在纯画图轮不算上下文，环和百分比仍来自最近一轮文字；后面多一个图片图标「N 张」，悬停写「…，生成 N 张图片」。只有画图轮时不画环。',
        steps: [
          '打开「历史记录里的图片」，看输入框上方左侧的脚注：上下文环、缓存命中，后面是图片图标和张数；悬停读完整说明。',
          '选 GPT Image 画一张：上下文仍是 21.1k，张数加一（GPT Image 没有上下文窗口，所以不显示百分比）。main 上这里会变成刚画的那一轮的 token 数。',
          '换回 Gemini Image：又是 21.1k / 32.8k（64%）。',
          '打开「画图（Chat 模式）」：只有画图轮，所以没有环，只有缓存命中（0%）和「N 张」。',
        ],
        note: '演示里的上下文到不了 80%，看不到警告色被保留的样子。',
        actions: [open(ROUTES.history), open(ROUTES.draw)],
      },
      {
        id: 'usage-panel',
        name: '会话面板里的用量',
        change:
          'main 上「上下文」总取最近一轮，第四格总是「模型调用 N 次」。现在有生图时第四格换成「生图 N 张」；只有画图轮时标题行换成「生成图片 N 张」，没有进度条；平铺布局的「上下文」格这时显示「—」。',
        steps: [
          '在「历史记录里的图片」点对话头的「会话面板」。',
          '点宽的「上下文」格进入「用量」：第四格是「生图 N 张」。',
          '在只画过图的对话里再看：标题行是「生成图片 N 张」。',
        ],
        actions: [open(ROUTES.history)],
      },
    ],
  },
  {
    id: 'settings',
    title: '会话面板与 Agent 设置',
    items: [
      {
        id: 'panel-image-cap',
        name: '会话面板「能力」里的画图',
        change:
          'main 上服务端列出的 image 工具只是一行通用的「image」。现在显示为「画图」（按需生成与编辑图片）；打开后下面多一行「画图模型 · 名称」（没选是「未选择」），展开列出所有能出图的模型。选中后，下次发送的 agent 里带 image_model。',
        steps: [
          '打开「Agent 画图工具」，确认是 Agent 模式，点对话头的「会话面板」。',
          '进入「能力」，打开「画图」开关（已开就跳过）：下面出现「画图模型 · …」，没选过时写「未选择」。',
          '点它展开，选 GPT Image：变成「画图模型 · GPT Image」。',
          '切到 Chat 模式再看：「能力」格是灰的。',
        ],
        actions: [open(ROUTES.agent)],
      },
      {
        id: 'agent-image-model',
        name: 'Agent 设置页的「画图模型」',
        change:
          'main 上 Agent 没有画图模型设置。现在勾上工具里的 image 后，下面多一行「画图模型」，默认「跟随上次选用」；点开是「选择画图模型」面板，第一项「跟随上次选用」，后面只列能出图的模型。保存时 spec 里带 image_model（空值不发）。',
        steps: [
          '打开「Agent 设置」：工具里 image 已勾上，下面「画图模型」行显示 GPT Image，右侧写「更换」。',
          '点这一行：标题是「选择画图模型」，第一项「跟随上次选用」，后面只有 GPT Image、Imagen、Gemini Image。',
          '选 Imagen：行里换成 Imagen，底部保存条亮起；点保存，展开「请求记录」：高亮的 image_model。',
          '取消勾选 image：「画图模型」行消失，已选的值仍会保存。',
        ],
        actions: [open(ROUTES.agentSettings)],
      },
      {
        id: 'agent-primary-filter',
        name: 'Agent 主模型列表只列能用工具的',
        change:
          'main 上「选择模型」列出全部模型。现在纯画图模型和不支持工具的出图模型都不出现；当前已选的模型即使不合格也保留，方便看到勾选。',
        steps: [
          '在「Agent 设置」点「模型」行，或直接打开主模型列表：只有 Claude Sonnet、DeepSeek Chat，没有三个画图模型。',
        ],
        actions: [open(ROUTES.agentSettings), open(ROUTES.agentModel)],
      },
      {
        id: 'preset-dirty',
        name: '已保存的 Agent 换画图模型算未保存修改',
        change:
          'main 上没有画图模型。现在会话里用的是已保存的 Agent 时，换画图模型会让回答者显示「有未保存修改」，可以保存或恢复；临时 Agent 只看工具开关，换画图模型本身不算修改。',
        steps: [
          '打开「Agent 画图工具」，在回答者菜单里选「画图助手」（写着「已保存」）。',
          '点「会话面板」，进入「能力」，把「画图模型」从 GPT Image 换成 Gemini Image，关掉面板。',
          '再打开回答者菜单：「画图助手」下写「有未保存修改」，多了「保存当前修改」和「恢复已保存配置」。',
          '点「恢复已保存配置」还原。',
        ],
        actions: [open(ROUTES.agent)],
      },
    ],
  },
  {
    id: 'other',
    title: '其他（分享预览、会话地图、历史记录映射）',
    items: [
      {
        id: 'share',
        name: '分享预览里的图片',
        change:
          'main 上分享预览和导出图里是 120px 缩略图。现在和对话里一样的排法，点图打开大图（不改变消息的勾选）；导出图里有过期格和少图提示，没有生成中的占位格。',
        steps: [
          '点上方「重新开始」，再打开「历史记录里的图片」（过期格只在重新开始后第一次打开时出现）。',
          '右键一条图片回复，选「多选」进入分享预览。',
          '在预览里点一张图：打开大图，消息的勾选不变。',
          '全选后导出分享图，看过期格子和少图提示。',
        ],
        note: '导出图里过期格子只留「图片链接已过期」，「刷新」按钮不印出来。',
        actions: [open(ROUTES.history)],
      },
      {
        id: 'map',
        name: '会话地图保留图片工具节点',
        change:
          'main 上只有工具调用的节点会被叠成「N 次工具调用」。现在工具返回了图片的节点单独成卡，摘要写工具名（如 generate_image），也不会被并进前面的工具堆。',
        steps: [
          '打开「Agent 画图工具」，点对话头的「会话地图」：先是总览，每轮一张工作卡。',
          '在第一轮的工作卡上点两次（第二次展开过程）：generate_image 和两次 Read 各是单独的卡片，没有被叠成「N 次工具调用」。',
        ],
        actions: [open(ROUTES.agent)],
      },
      {
        id: 'history-mapping',
        name: '重新加载后图片不丢',
        change:
          'main 上重载后签名失败的图消失，回复图没有存储标识和模型信息。现在重载后签名失败的图变成可刷新的过期格，只有过期图的回复也照样显示，大图顶部的模型和参数、图片下的少图提示都在；重载后不会出现生成中的占位格。',
        steps: [
          '点上方「重新开始」，再打开「历史记录里的图片」。',
          '过期格、「实际生成 3 / 4 张」、大图顶部的模型和参数都还在。',
        ],
        actions: [open(ROUTES.history)],
      },
    ],
  },
]

/** Changes this demo cannot show, from the UI map. */
export const unseenChanges: string[] = [
  '被安全审核拦下的图：图片下方写「已生成 N 张，另有 M 张未通过安全审核」，全被拦时写「M 张图片未通过安全审核」且没有图；服务端给了原话就照原话显示。界面已支持，但服务端现在直接画图时不发拦截张数，本演示也就不模拟。',
  '浏览器后退或前进从缓存恢复页面时（手机 Safari 常见），账户活动流断开重连并拿到新快照，侧栏运行状态和发送或排队的判断不会停在旧状态。',
  '手机上「保存」走系统分享面板：点按时同步调起，取消不提示，预取期间按钮写「准备中…」。需要触屏设备。',
  '状态不确定的排队项重试时，沿用排队时冻结的送达方式和模型设置。',
  '重新加载后，单独运行的画图排队项按服务端返回的 isolated 恢复成置灰状态（本演示重载会清空后端，所以看不到）。',
  '服务端拒绝把单独运行的画图排队项改成别的送达方式（400 invalid_inbox_item）。',
  '模型目录缓存版本从 3 升到 4：旧缓存没有能力字段，升级后丢弃一次重新拉取。',
  'GET /api/models/presets 也带上了 modalities、supports_tools、official_image_capabilities，界面还没用到。',
  '分享导出图里的图片用了懒加载，离屏导出时理论上可能没加载上；这一点没实际跑过。',
  '其余是纯重构：附件逻辑拆到 useComposerAttachments，工具元数据解析拆到 agUiImageEvents，发送拆到 sendChatPayload 等，行为不变。',
]
