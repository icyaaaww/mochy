// Sample every animation frame: the outgoing settings page must never become chat.
const fs = require('node:fs')
const { connect } = require('./local-ui-cdp.cjs')
const out = process.env.UI_VALIDATION_OUT || '/tmp/settings-back'
;(async () => {
  const c = await connect()
  const results = []
  let originalTheme
  const click = async (expression) => {
    await c.ev(expression + '.click()')
    await c.wait(450)
  }
  try {
    fs.mkdirSync(out, { recursive: true })
    originalTheme = await c.ev("localStorage.getItem('eino_flow_ui:v1:theme')")
    for (const theme of ['light', 'dark']) {
      for (const rememberedChat of [true, false]) {
        const width = rememberedChat ? 390 : 320
        await c.viewport(width, 844)
        await c.nav(rememberedChat ? '/chat/c/capability-demo' : '/chat/settings')
        await c.ev(
          `(async()=>{const{usePreferenceStore}=await import('/src/shared/stores/preferenceStore.ts');usePreferenceStore().setTheme('${theme}')})()`
        )
        if (rememberedChat) {
          await click(`document.querySelector('[aria-label="打开对话列表"]')`)
          await click(
            `[...document.querySelectorAll('nav[aria-label="主导航"] button')].find(b=>b.textContent.includes('设置'))`
          )
        }
        for (const section of ['显示', '模型与 Agent', '功能']) {
          await click(
            `[...document.querySelectorAll('.sidebar-container button')].find(b=>b.textContent.includes('${section}'))`
          )
          const frames = await c.ev(`new Promise(resolve=>{
            const sheet=document.querySelector('.conversation-sheet');
            const title=sheet.querySelector('h2').textContent;
            const samples=[];const start=performance.now();
            document.querySelector('[aria-label="返回"]').click();
            function sample(){
              const r=sheet.getBoundingClientRect();
              samples.push({ms:Math.round(performance.now()-start),x:r.x,
                visible:r.right>0&&r.left<innerWidth-1,
                chat:!!sheet.querySelector('.chat-frame'),
                title:sheet.querySelector('h2')?.textContent||null});
              if(performance.now()-start<550)requestAnimationFrame(sample);
              else resolve({title,samples,path:location.pathname,
                rootVisible:!!document.querySelector('.sidebar-container button'),
                overflow:document.documentElement.scrollWidth>innerWidth});
            }requestAnimationFrame(sample)
          })`)
          const visible = frames.samples.filter((f) => f.visible)
          const passed =
            frames.path === '/chat/settings' &&
            !frames.overflow &&
            visible.length > 0 &&
            visible.every((f) => !f.chat && f.title === frames.title) &&
            !frames.samples.at(-1).visible
          results.push({ theme, rememberedChat, width, section, passed, ...frames })
          if (!passed) throw Error(JSON.stringify(results.at(-1)))
        }
        await c.shot(`${out}/${theme}-${width}-root.png`)
      }
    }
    await c.call('Emulation.setEmulatedMedia', {
      features: [{ name: 'prefers-reduced-motion', value: 'reduce' }],
    })
    await click(
      `[...document.querySelectorAll('.sidebar-container button')].find(b=>b.textContent.includes('显示'))`
    )
    await click(`document.querySelector('[aria-label="返回"]')`)
    const reduced = await c.ev(
      `location.pathname==='/chat/settings'&&!document.querySelector('.conversation-sheet [aria-label="返回"]')`
    )
    results.push({ name: 'reduced-motion', passed: reduced })
    if (!reduced) throw Error('Reduced motion did not settle')
    console.log(`${results.length} settings back checks passed`)
  } finally {
    fs.writeFileSync(`${out}/report.json`, JSON.stringify(results, null, 2))
    try {
      if (originalTheme !== undefined) {
        await c.ev(
          `localStorage.${originalTheme === null ? 'removeItem' : 'setItem'}('eino_flow_ui:v1:theme'${originalTheme === null ? '' : ',' + JSON.stringify(originalTheme)})`
        )
      }
      await c.nav('/chat/settings')
    } finally {
      await c.close()
    }
  }
})().catch((e) => {
  console.error(e)
  process.exitCode = 1
})
