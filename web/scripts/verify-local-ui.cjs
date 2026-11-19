// Local 5197 preview and existing Chrome CDP 9222. Uses built-in demo data;
// never sends messages or saves provider/model/agent configuration.
const fs = require('node:fs')
const { connect } = require('./local-ui-cdp.cjs')
const out = process.env.UI_VALIDATION_OUT || 'test-results/validation/local-polish'
;(async () => {
  fs.mkdirSync(out, { recursive: true })
  const c = await connect()
  try {
    const results = []
    const check = (name, value) => {
      if (!value) throw Error(name)
      results.push({ name, passed: true })
    }
    const click = async (selector) => {
      await c.ev(`document.querySelector(${JSON.stringify(selector)}).click()`)
      await c.wait(400)
    }
    const setTheme = async (theme) =>
      c.ev(
        `(async()=>{const{usePreferenceStore}=await import('/src/shared/stores/preferenceStore.ts');usePreferenceStore().setTheme('${theme}')})()`
      )
    for (const theme of ['light', 'dark']) {
      await c.nav('/chat/c/capability-demo')
      await setTheme(theme)
      for (const width of [1440, 1024, 390, 320]) {
        await c.viewport(width, 900)
        await c.wait(450)
        const rect = await c.ev(
          `(()=>{const e=document.querySelector('.chat-input-integrated'),r=e.getBoundingClientRect();const buttons=[...e.querySelectorAll('button')].filter(b=>b.getBoundingClientRect().width&&b.offsetParent!==null);return{height:r.height,inside:r.left>=0&&r.right<=innerWidth&&r.bottom<=innerHeight,overflow:document.documentElement.scrollWidth>innerWidth,buttonsInside:buttons.every(b=>{const x=b.getBoundingClientRect();return x.left>=r.left&&x.right<=r.right})}})()`
        )
        check(
          `chat-${theme}-${width}`,
          rect.inside && !rect.overflow && rect.buttonsInside && rect.height < 130
        )
        results[results.length - 1].geometry = rect
        await c.shot(`${out}/chat-${theme}-${width}.png`)
        await click('.model-selector > button')
        check(
          `model-picker-${theme}-${width}`,
          await c.ev(
            `(()=>{const e=document.querySelector('.model-selector .absolute.bottom-full');const r=e?.getBoundingClientRect();return !!r&&r.left>=0&&r.right<=innerWidth&&r.top>=0})()`
          )
        )
        await click('.model-selector > button')
      }
      // Tools use keyboard-operable summaries. Scroll them into the actual viewport.
      await c.viewport(1440, 900)
      await c.ev(`document.querySelector('.tool-disclosure').scrollIntoView({block:'center'})`)
      await c.wait(200)
      check(
        `tools-collapsed-${theme}`,
        await c.ev(
          `[...document.querySelectorAll('.tool-disclosure')].every(e=>e.getAttribute('aria-expanded')==='false')`
        )
      )
      await c.ev(`document.querySelector('.tool-disclosure').focus()`)
      await c.call('Input.dispatchKeyEvent', {
        type: 'keyDown',
        key: 'Enter',
        code: 'Enter',
        windowsVirtualKeyCode: 13,
      })
      await c.call('Input.dispatchKeyEvent', {
        type: 'keyUp',
        key: 'Enter',
        code: 'Enter',
        windowsVirtualKeyCode: 13,
      })
      check(
        `tools-keyboard-${theme}`,
        await c.ev(
          `document.querySelector('.tool-disclosure').getAttribute('aria-expanded')==='true'`
        )
      )
      await c.shot(`${out}/tools-${theme}-1440.png`)
      await c.nav('/chat/settings/models')
      await setTheme(theme)
      await click('.management-add')
      await c.ev(
        `(async()=>{const inputs=document.querySelector('.model-form-fields').querySelectorAll('input');for(const [i,e] of [...inputs].entries()){e.value=['local-ui-draft','保留草稿'][i];e.dispatchEvent(new Event('input',{bubbles:true}));await new Promise(r=>setTimeout(r,50))}})()`
      )
      await click('.management-add')
      for (const width of [1440, 1024, 390, 320, 1440]) {
        await c.viewport(width, 900)
        await c.wait(450)
        const form = await c.ev(
          `(()=>{const f=document.querySelector('.model-form-fields');const [a,b]=[...f.querySelectorAll('input')];return{draft:b.value,id:a.value,twoColumns:a.getBoundingClientRect().top===b.getBoundingClientRect().top,overflow:document.documentElement.scrollWidth>innerWidth,save:[...f.parentElement.querySelectorAll('button')].some(b=>b.textContent.trim()==='添加')}})()`
        )
        check(
          `model-form-${theme}-${width}`,
          form.draft === '保留草稿' &&
            form.id === 'local-ui-draft' &&
            !form.overflow &&
            form.save &&
            (width === 1440 ? form.twoColumns : width < 768 ? !form.twoColumns : true)
        )
        await c.shot(`${out}/models-${theme}-${width}.png`)
      }
      for (const label of ['Provider', 'Agent']) {
        await c.ev(
          `document.querySelector('.management-toolbar [data-tab="${label === 'Provider' ? 'providers' : 'agents'}"]').click()`
        )
        await c.wait(400)
        await click('.management-add')
        const first = await c.ev(
          `(()=>{const roots=[...document.querySelectorAll('.provider-agent-layout')];const r=roots[${label === 'Provider' ? 0 : 1}];const e=[...r.querySelectorAll('input')].find(e=>!e.closest('[inert]')&&e.getBoundingClientRect().height>0);if(!e)return null;e.value='局部改动草稿';e.dispatchEvent(new Event('input',{bubbles:true}));return{placeholder:e.placeholder,top:e.getBoundingClientRect().top}})()`
        )
        check(`${label}-form-open-${theme}`, first && first.top > 0 && first.top < 300)
        await click('.management-add')
        await c.viewport(320, 900)
        await c.wait(450)
        check(
          `${label}-draft-${theme}`,
          await c.ev(
            `[...document.querySelectorAll('.provider-agent-layout input')].some(e=>e.value==='局部改动草稿')`
          )
        )
        await c.shot(`${out}/${label.toLowerCase()}-${theme}-320.png`)
        await c.viewport(1440, 900)
        await c.wait(300)
      }
    }
    await c.nav('/chat/c/capability-demo')
    await setTheme('light')
    await c.viewport(1440, 900)
    fs.writeFileSync(`${out}/browser-report.json`, JSON.stringify(results, null, 2))
    console.log(`${results.length} checks passed`)
  } finally {
    await c.close()
  }
})().catch((e) => {
  console.error(e)
  process.exit(1)
})
