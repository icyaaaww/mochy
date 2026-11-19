// Existing Chrome CDP, built-in demo only. No messages or configuration saves.
const fs = require('node:fs')
const { connect } = require('./local-ui-cdp.cjs')
const out = process.env.UI_VALIDATION_OUT || 'test-results/validation/material-polish'
;(async () => {
  fs.mkdirSync(out, { recursive: true })
  const c = await connect()
  const results = []
  const check = (name, value) => {
    results.push({ name, value })
    if (!value) throw Error(name)
  }
  const original = await c.ev(`localStorage.getItem('eino_flow_ui:v1:theme')`)
  try {
    for (const theme of ['light', 'dark']) {
      await c.ev(`localStorage.setItem('eino_flow_ui:v1:theme','${theme}')`)
      await c.nav('/chat/c/capability-demo')
      for (const width of [1440, 1024, 390, 320]) {
        await c.viewport(width, 900)
        await c.wait(500)
        check(
          `${theme}-${width}-material`,
          await c.ev(`(()=>{
          const e=document.querySelector('.chat-frame'),s=getComputedStyle(e),rim=getComputedStyle(e,'::after');
          const controls=[...document.querySelectorAll('.compose-controls button')];
          return s.borderTopWidth==='0px'&&s.borderRightWidth==='0px'&&s.maskImage==='none'&&s.pointerEvents!=='none'&&s.backdropFilter==='blur(8px)'&&s.backgroundImage.includes('radial-gradient(')&&
            controls.every(b=>getComputedStyle(b).backdropFilter==='none'&&getComputedStyle(b).boxShadow==='none')&&
            document.documentElement.scrollWidth<=innerWidth&&
            (innerWidth>=768?rim.content!=='none'&&rim.maskComposite.includes('exclude')&&rim.pointerEvents==='none':rim.content==='none'&&s.boxShadow==='none');
        })()`)
        )
        await c.shot(`${out}/chat-${theme}-${width}.png`)
        await c.ev(`document.querySelector('.model-selector > button').click()`)
        await c.wait(200)
        check(
          `${theme}-${width}-popup`,
          await c.ev(`(()=>{
          const e=document.querySelector('.model-selector .workspace-popover'),s=getComputedStyle(e),r=e.getBoundingClientRect();
          return s.backgroundColor.endsWith('0.96)')&&r.left>=0&&r.right<=innerWidth&&r.top>=0;
        })()`)
        )
        await c.ev(`document.querySelector('.model-selector > button').click()`)
      }
      await c.viewport(1440, 900)
      await c.wait(750)
      await c.ev(`document.documentElement.classList.add('no-shadow')`)
      await c.wait(350)
      check(
        `${theme}-no-shadow`,
        await c.ev(
          `(()=>{const s=getComputedStyle(document.querySelector('.chat-frame'));return s.boxShadow==='none'&&s.backgroundImage.includes('radial-gradient(')&&s.borderTopColor===s.borderBottomColor&&s.borderTopColor===s.borderRightColor})()`
        )
      )
      await c.ev(`document.documentElement.classList.remove('no-shadow')`)
      await c.call('Emulation.setEmulatedMedia', {
        features: [{ name: 'prefers-reduced-transparency', value: 'reduce' }],
      })
      await c.wait(350)
      check(
        `${theme}-opaque-fallback`,
        await c.ev(
          `(()=>{const s=getComputedStyle(document.querySelector('.chat-frame'));return s.backgroundImage==='none'&&s.backdropFilter==='none'&&s.backgroundColor.startsWith('rgb(')})()`
        )
      )
      await c.shot(`${out}/opaque-${theme}.png`)
      await c.call('Emulation.setEmulatedMedia', { features: [] })
      await c.nav('/chat/settings/models')
      check(
        `${theme}-single-region`,
        await c.ev(`!document.querySelector('.workspace-material .workspace-material')`)
      )
      await c.shot(`${out}/models-${theme}.png`)
    }
    fs.writeFileSync(`${out}/material-report.json`, JSON.stringify(results, null, 2))
    console.log(`${results.length} material checks passed`)
  } finally {
    await c.ev(
      `document.documentElement.classList.remove('no-shadow');${original === null ? "localStorage.removeItem('eino_flow_ui:v1:theme')" : `localStorage.setItem('eino_flow_ui:v1:theme',${JSON.stringify(original)})`}`
    )
    await c.call('Emulation.setEmulatedMedia', { features: [] })
    await c.viewport(1440, 900)
    await c.nav('/chat/c/capability-demo')
    await c.close()
  }
})().catch((e) => {
  console.error(e)
  process.exit(1)
})
