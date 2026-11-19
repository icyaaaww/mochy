// Validate the mobile list reveal with the demo conversation. Never sends a message.
const fs = require('node:fs')
const { connect } = require('./local-ui-cdp.cjs')
const out = process.env.UI_VALIDATION_OUT || '/tmp/mobile-list-sheet'
;(async () => {
  const c = await connect()
  const results = []
  const check = (name, passed, detail) => {
    results.push({ name, passed, detail })
    if (!passed) throw Error(name + ': ' + JSON.stringify(detail))
  }
  const click = async (selector) => {
    await c.ev(`document.querySelector(${JSON.stringify(selector)}).click()`)
    await c.wait(450)
  }
  let originalTheme
  let originalDraft
  try {
    fs.mkdirSync(out, { recursive: true })
    originalTheme = await c.ev("localStorage.getItem('eino_flow_ui:v1:theme')")
    await c.nav('/chat/c/capability-demo')
    originalDraft = await c.ev("document.querySelector('.chat-input-integrated textarea').value")
    for (const theme of ['light', 'dark']) {
      await c.ev(
        `(async()=>{const{usePreferenceStore}=await import('/src/shared/stores/preferenceStore.ts');usePreferenceStore().setTheme('${theme}')})()`
      )
      for (const width of [390, 320]) {
        await c.viewport(width, 844)
        await c.wait(550)
        await c.ev(
          `(()=>{const t=document.querySelector('.chat-input-integrated textarea');t.value='保留这份草稿';t.dispatchEvent(new Event('input',{bubbles:true}));window.__sheetCard=document.querySelector('.chat-frame')})()`
        )
        await click('[aria-label="打开对话列表"]')
        const geometry = await c.ev(
          `(()=>{const p=document.querySelector('.conversation-sheet'),r=p.getBoundingClientRect(),s=document.querySelector('.sidebar-container'),nav=document.querySelector('nav[aria-label="主导航"]'),n=nav.getBoundingClientRect();return{path:location.pathname,sheetLeft:r.left,sheetWidth:r.width,radius:getComputedStyle(p).borderTopLeftRadius,sidebar:s.getBoundingClientRect().width,navWidth:n.width,navInside:n.left>=0&&n.right<=innerWidth&&n.bottom<=innerHeight,navClickable:[...nav.querySelectorAll('button')].every(b=>{const q=b.getBoundingClientRect();return b.contains(document.elementFromPoint(q.x+q.width/2,q.y+q.height/2))}),sameCard:window.__sheetCard===document.querySelector('.chat-frame'),inert:document.querySelector('.chat-frame').inert,overflow:document.documentElement.scrollWidth>innerWidth}})()`
        )
        check(
          `reveal-${theme}-${width}`,
          geometry.path === '/chat' &&
            Math.abs(width - geometry.sheetLeft - 56) < 1 &&
            Math.abs(geometry.navWidth - (width - 24)) < 1 &&
            geometry.radius === '32px' &&
            geometry.navInside &&
            geometry.navClickable &&
            geometry.sameCard &&
            geometry.inert &&
            !geometry.overflow,
          geometry
        )
        await c.shot(`${out}/list-${theme}-${width}.png`)
        await click('.conversation-resume')
        check(
          `resume-${theme}-${width}`,
          await c.ev(
            `location.pathname==='/chat/c/capability-demo'&&document.querySelector('.chat-input-integrated textarea').value==='保留这份草稿'&&window.__sheetCard===document.querySelector('.chat-frame')&&!document.querySelector('.chat-frame').inert`
          )
        )
        // Browser back follows the list history entry, without replaying the reveal.
        await c.ev('history.back()')
        await c.wait(450)
        check(
          `native-back-${theme}-${width}`,
          await c.ev(
            "location.pathname==='/chat'&&!!document.querySelector('.conversation-resume')&&getComputedStyle(document.querySelector('.conversation-sheet')).transitionDuration==='0s'"
          )
        )
        await click('.conversation-resume')
      }
    }
    await click('[aria-label="打开对话列表"]')
    await c.ev(
      "[...document.querySelectorAll('nav[aria-label=\"主导航\"] button')].find(b=>b.textContent.includes('设置')).click()"
    )
    await c.wait(450)
    check(
      'settings-uses-full-width',
      await c.ev(
        "location.pathname==='/chat/settings'&&!document.querySelector('.conversation-resume')&&Math.abs(document.querySelector('.sidebar-container').getBoundingClientRect().width-innerWidth)<1"
      )
    )
    await c.ev(
      "[...document.querySelectorAll('nav[aria-label=\"主导航\"] button')].find(b=>b.textContent.includes('消息')).click()"
    )
    await c.wait(450)
    check('return-from-settings', await c.ev("!!document.querySelector('.conversation-resume')"))
    await click('.conversation-resume')
    for (const width of [768, 1024, 1440]) {
      await c.viewport(width, 900)
      await c.wait(650)
      check(
        `desktop-${width}`,
        await c.ev(
          "!document.querySelector('.mobile-conversation-stack')&&document.querySelector('.chat-input-integrated').getBoundingClientRect().bottom<=innerHeight&&document.documentElement.scrollWidth<=innerWidth"
        )
      )
    }
    await c.viewport(390, 844)
    await c.wait(650)
    await c.call('Emulation.setEmulatedMedia', {
      features: [{ name: 'prefers-reduced-motion', value: 'reduce' }],
    })
    await click('[aria-label="打开对话列表"]')
    check(
      'reduced-motion',
      await c.ev(
        "getComputedStyle(document.querySelector('.conversation-sheet')).transitionDuration==='0s'"
      )
    )
    await click('.conversation-resume')
  } finally {
    try {
      if (originalDraft !== undefined) {
        await c.ev(
          `(()=>{const t=document.querySelector('.chat-input-integrated textarea');if(t){t.value=${JSON.stringify(originalDraft)};t.dispatchEvent(new Event('input',{bubbles:true}))}})()`
        )
      }
      if (originalTheme !== undefined) {
        await c.ev(
          `localStorage.${originalTheme === null ? 'removeItem' : 'setItem'}('eino_flow_ui:v1:theme'${originalTheme === null ? '' : ',' + JSON.stringify(originalTheme)})`
        )
      }
      await c.nav('/chat/c/capability-demo')
      fs.writeFileSync(`${out}/report.json`, JSON.stringify(results, null, 2))
    } finally {
      await c.close()
    }
  }
  console.log(`${results.length} mobile sheet checks passed`)
})().catch((e) => {
  console.error(e)
  process.exitCode = 1
})
