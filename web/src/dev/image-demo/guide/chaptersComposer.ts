import { ROUTES, device, open, type GuideChapter } from './types'

export const composerChapters: GuideChapter[] = [
  {
    id: 'models',
    title: '选模型（对话/画图分页、Agent 过滤与自动切换）',
    items: [
      {
        id: 'model-badges',
        name: 'Chat 菜单里的「对话 / 画图」分页与「多轮」轻标',
        change:
          'main 上所有模型混排在一列里。现在 Chat 模式下，浮窗顶部用内凹玻璃切换药丸把模型分成「对话」和「画图」两页（各带数量，打开时自动落到当前模型所在页；支持点击、左右方向键与药丸上同方向拖拽）；画图页里只有能出文字也能出图的模型（Gemini Image）旁标「多轮」，纯画图模型不再重复贴标签，对话模型不变。',
        steps: [
          '打开「画图（Chat 模式）」。',
          '点输入框工具栏左边的模型药丸，展开模型菜单：当前是 GPT Image，浮窗自动停在「画图 3」页。',
          '看列表：GPT Image、Imagen 旁留空；Gemini Image 旁有「多轮」轻标。',
          '点顶部切换药丸的「对话 2」（或在药丸上向左轻拖）：切到对话页，Claude Sonnet、DeepSeek Chat 都没有角标。',
        ],
        actions: [open(ROUTES.draw)],
      },
      {
        id: 'agent-filter',
        name: 'Agent 模式只列能调用工具的模型',
        change:
          'main 上两种模式列同一份清单。现在 Agent 模式只列能用工具的模型，纯画图模型和不支持工具的出图模型都不出现，也不画角标；存在已保存 Agent 时，模型列表收在浮窗底部的「使用模型」二级页里。Chat 模式下选着不能用工具的模型时，「切换为 Agent」图标变淡。',
        steps: [
          '在「画图（Chat 模式）」里保持 GPT Image，展开模型菜单，悬停「切换为 Agent」：图标是淡的，提示写「切换为 Agent（将自动切回兼容模型）」。',
          '切到 Agent 后再展开菜单，点底部的「使用模型」进入模型页：只剩 Claude Sonnet、DeepSeek Chat；GPT Image、Imagen、Gemini Image 都不能用工具，不再出现。',
        ],
        actions: [open(ROUTES.draw)],
      },
      {
        id: 'agent-autoswitch',
        name: '切到 Agent 时自动换成能用工具的模型',
        change:
          'main 上直接切模式，不能用工具的模型留在 Agent 里。现在自动换成上次在 Agent 用的模型（没有就取第一个能用工具的），输入框上方闪过 2 秒绿色提示。切回 Chat 不改模型。',
        steps: [
          '在「画图（Chat 模式）」选 GPT Image。',
          '点「切换为 Agent」：模型变成 Claude Sonnet，输入框上方闪过「已切换至 Claude Sonnet 进入 Agent 模式」。',
          '再点「切换为 Chat」：模型保持 Claude Sonnet，没有提示。',
        ],
        note: '一个能用工具的模型都没有时会留在 Chat 并提示「当前没有支持 Agent 模式的模型」，本演示的模型表里看不到这种情况。',
        actions: [open(ROUTES.draw)],
      },
    ],
  },
  {
    id: 'params',
    title: '画图参数',
    items: [
      {
        id: 'params-popover',
        name: '工具栏里的「画图参数」',
        change:
          'main 上没有。选出图模型且它声明了可调项时，工具栏多一个「画图参数」药丸。弹层只出现模型声明过的组：比例、分辨率、数量（最多 4 张）、画质、背景，每组第一项是「自动」。设了值的药丸变成强调色，标签变成摘要，如「16:9 · high · 透明 · 2张」。',
        steps: [
          '打开「画图（Chat 模式）」，确认模型是 GPT Image。',
          '点「画图参数」，选比例 16:9、数量 2 张、背景 透明：点一下立刻生效，没有确认按钮。',
          '点空白处关掉弹层：药丸变成强调色并显示摘要。',
          '再打开，点右上角的重置图标（全部恢复自动）：药丸回到「画图参数」，重置图标变灰。',
          '展开模型菜单切到「对话」页换 Claude Sonnet：药丸消失。',
        ],
        actions: [open(ROUTES.draw)],
      },
      {
        id: 'params-narrow',
        name: '窄屏时药丸收起',
        change:
          '新控件的窄屏规则：对话区 ≤607px 宽时只显示一个值或「N 项」，什么都没设只剩图标；≤359px 时变成 28px 圆形图标，设了值右上角有小圆点。320 到 1440 宽之间工具栏始终一行、不重叠。',
        steps: [
          '先在弹层里设两项（如 16:9 和 2 张）。',
          '切「手机 390」：标签变成「2 项」。',
          '把其中一项改回自动：标签只显示剩下那一项的值。',
          '切「最窄 320」：变成圆形图标，右上角有小圆点；全部恢复自动后圆点消失。',
          '切回「自适应」：完整摘要回来（右侧应用够宽时）。',
        ],
        note: '规则看的是对话区宽度，不是窗口宽度；「平板 768」下侧栏会占掉一部分，所以也可能已经收起。',
        actions: [open(ROUTES.draw), device('phone'), device('narrow'), device('auto')],
      },
      {
        id: 'params-rules',
        name: '弹层的开合规则',
        change:
          '新控件的交互：Esc 关闭并把焦点还给药丸；点外面关闭，但在弹层里按下再拖出去不算；和思考控制互斥；换模式或换模型时两个弹层都关。弹层 280px 宽，对齐药丸居中，离屏幕边至少 14px。',
        steps: [
          '在「画图」页选 Gemini Image：工具栏同时有思考控制和「画图参数」。',
          '打开「画图参数」，再点思考控制：「画图参数」自动关闭，反过来也一样。',
          '打开「画图参数」，按 Esc：弹层关闭，焦点框回到药丸上。',
          '切「最窄 320」再打开：弹层不出界，左右留着边距。',
        ],
        actions: [open(ROUTES.draw), device('narrow'), device('auto')],
      },
      {
        id: 'params-memory',
        name: '每个模型各记各的参数',
        change:
          'main 上没有画图参数。现在参数按模型分别记住：GPT Image 的设置不会带到 Gemini Image，换回来又恢复；刷新后还在（存在 localStorage）。超出模型声明范围的值会被丢掉。',
        steps: [
          '在 GPT Image 上设 16:9、2 张。',
          '换成 Gemini Image：药丸显示它自己的参数（第一次是「画图参数」）。',
          '换回 GPT Image：16:9、2 张还在。',
          '点上方「重新开始」：应用重载后参数还在。',
          '点「清空记忆」：参数和记住的模型一起清掉。',
        ],
        actions: [open(ROUTES.draw)],
      },
    ],
  },
  {
    id: 'composer',
    title: '输入框（占位、思考控制、发送键、附件上限与拖拽粘贴）',
    items: [
      {
        id: 'thinking-hidden',
        name: '纯画图模型不显示思考控制',
        change:
          'main 上每个模型都有思考控制，请求里也总带 thinking。现在纯画图模型（GPT Image、Imagen）不显示它，也不发 thinking；Gemini Image 这种能出文字的模型两个控件都在。',
        steps: [
          '在「画图（Chat 模式）」里依次选 GPT Image、Gemini Image（均在「画图」页），再切到「对话」页选 Claude Sonnet，看工具栏里思考控制在不在。',
          '用 GPT Image 发一条，展开下方「请求记录」里最新的 POST …/messages（排在它上面的 …/ack 只是把这轮标为已读）：agent 里没有 thinking。',
        ],
        actions: [open(ROUTES.draw)],
      },
      {
        id: 'placeholder',
        name: '占位文字随模型变',
        change:
          'main 上永远是「输入消息」。纯画图模型写「描述想画的画面（仅发本条，不读上文）」；附了图变成「描述如何修改或参考这些图片…」；只能文生图的模型写「描述想画的画面（仅文生图，仅发本条）」。',
        steps: [
          'GPT Image，输入框为空：看占位文字。',
          '附一张图（工具栏图片按钮，或在输入框里粘贴截图）：占位立刻改变；删掉图又变回来。',
          '换 Imagen：占位写「仅文生图」。',
          '切到「对话」页换 Claude Sonnet：回到「输入消息」。',
        ],
        actions: [open(ROUTES.draw)],
      },
      {
        id: 'send-button',
        name: '发送键：画图模型必须写描述',
        change:
          'main 上有字或有图就能发，有内容时发送键顶替停止和继续。现在纯画图模型必须有文字：只附图不写字时发送键显示但置灰；图片超过模型上限也置灰。文字模型不变，只发图也行。',
        steps: [
          'GPT Image，只附一张图不写字：发送键是灰的。',
          '写一句描述：发送键亮起。',
          '切到「对话」页换 Claude Sonnet，删掉文字只留图：可以直接发。',
        ],
        actions: [open(ROUTES.draw)],
      },
      {
        id: 'attachments',
        name: '附图上限、上传按钮、粘贴和拖拽',
        change:
          'main 上所有模型都是 4 张上限，上传按钮只在运行中置灰。现在上限跟着模型：不收图的模型（Imagen、DeepSeek Chat）上传按钮置灰，粘贴或拖进来只提示「当前模型不支持上传图片」；超出时提示「最多添加 N 张图片」，N 是该模型的上限。附图后换成收不下的模型，出现红字并禁止发送。',
        steps: [
          'GPT Image：用工具栏图片按钮选图，或把图片文件拖到对话卡片上（整张卡片显示「松开即可上传图片」），或在输入框里粘贴截图。',
          '继续加到超过 4 张：提示「最多添加 4 张图片」。',
          '附着 4 张换 Gemini Image（最多 3 张）：红字「当前模型最多支持 3 张参考图，请先移除多余图片」，发送键灰着。',
          '换 Imagen：上传按钮变灰，悬停写「当前模型不支持上传图片」；已附的图上方出现红字「当前模型不支持图片输入，请移除图片或切换支持图片的模型」，发送键灰着。',
          '换回 GPT Image：红字消失。',
        ],
        note: '编辑旧消息时的输入框没接模型上限，仍按 4 张算。',
        actions: [open(ROUTES.draw)],
      },
    ],
  },
]
