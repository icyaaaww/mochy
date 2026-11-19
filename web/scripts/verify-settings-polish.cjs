// Run against the existing local Chrome session. No model configuration is saved.
const fs = require('node:fs')
const { connect } = require('./local-ui-cdp.cjs')
const out = process.env.UI_VALIDATION_OUT || '/tmp/settings-polish-validation'
;(async () => {
  fs.mkdirSync(out, { recursive: true })
  const c = await connect()
  const results = []
  const check = (name, value) => {
    results.push({ name, passed: !!value })
    if (!value) throw Error(name)
  }
  const original = await c.ev(
    `Object.fromEntries(['theme','show_shadow'].map(k=>[k,localStorage.getItem('eino_flow_ui:v1:'+k)]))`
  )
  try {
    for (const theme of ['light', 'dark']) {
      await c.ev(`localStorage.setItem('eino_flow_ui:v1:theme','${theme}')`)
      for (const width of [1440, 1024, 390, 320]) {
        await c.viewport(width, 900)
        await c.nav('/chat/settings/display')
        check(
          `${theme}-${width}-display`,
          await c.ev(`(()=>{
          const roots=[...document.querySelectorAll('.settings-toggle')];
          const keys=roots.map(e=>e.getAttribute('aria-label'));
          return document.querySelectorAll('.display-group').length===3&&roots.length===9&&new Set(keys).size===9&&
            roots.every(e=>{const r=e.getBoundingClientRect();return r.width>0&&r.left>=0&&r.right<=innerWidth&&e.querySelectorAll('[aria-pressed="true"]').length===1})&&
            document.documentElement.scrollWidth<=innerWidth;
        })()`)
        )
        if (width >= 768)
          check(
            `${theme}-${width}-navigation`,
            await c.ev(
              `document.querySelectorAll('nav [aria-current="page"]').length===1&&document.querySelector('nav [aria-current="page"]').title==='Settings'`
            )
          )
        await c.shot(`${out}/display-${theme}-${width}.png`)
        await c.nav('/chat/settings/models')
        check(
          `${theme}-${width}-models`,
          await c.ev(`(()=>{
          const actions=[...document.querySelectorAll('.management-row-actions button')];
          return actions.length>0&&actions.every(e=>{const r=e.getBoundingClientRect();return r.width>=32&&r.left>=0&&r.right<=innerWidth&&getComputedStyle(e.parentElement).opacity==='1'})&&document.documentElement.scrollWidth<=innerWidth;
        })()`)
        )
        await c.shot(`${out}/models-${theme}-${width}.png`)
      }
    }
    await c.viewport(390, 900)
    await c.nav('/chat/settings/display')
    await c.ev(
      `(()=>{const b=[...document.querySelector('[aria-label="界面阴影"]').querySelectorAll('button')].find(b=>b.textContent.trim()==='关闭');b.scrollIntoView({block:'center'});b.focus()})()`
    )
    await c.call('Input.dispatchKeyEvent', {
      type: 'rawKeyDown',
      key: 'Enter',
      code: 'Enter',
      windowsVirtualKeyCode: 13,
    })
    await c.call('Input.dispatchKeyEvent', { type: 'char', text: '\r' })
    await c.call('Input.dispatchKeyEvent', {
      type: 'keyUp',
      key: 'Enter',
      code: 'Enter',
      windowsVirtualKeyCode: 13,
    })
    await c.wait(250)
    check('keyboard-toggle', await c.ev(`document.documentElement.classList.contains('no-shadow')`))
    await c.nav('/chat/settings/display')
    check(
      'preference-refresh',
      await c.ev(
        `document.documentElement.classList.contains('no-shadow')&&document.querySelector('[aria-label="界面阴影"] [aria-pressed="true"]').textContent.trim()==='关闭'`
      )
    )
    await c.call('Emulation.setTouchEmulationEnabled', { enabled: true })
    await c.wait(250)
    check(
      'coarse-targets',
      await c.ev(
        `[...document.querySelectorAll('.settings-toggle button')].every(e=>e.getBoundingClientRect().height>=44)`
      )
    )
    fs.writeFileSync(`${out}/report.json`, JSON.stringify(results, null, 2))
    console.log(`${results.length} settings checks passed`)
  } finally {
    await c.call('Emulation.setTouchEmulationEnabled', { enabled: false })
    await c.ev(
      `Object.entries(${JSON.stringify(original)}).forEach(([k,v])=>v===null?localStorage.removeItem('eino_flow_ui:v1:'+k):localStorage.setItem('eino_flow_ui:v1:'+k,v))`
    )
    await c.viewport(1440, 900)
    await c.nav('/chat/c/capability-demo')
    await c.close()
  }
})().catch((e) => {
  console.error(e)
  process.exitCode = 1
})
