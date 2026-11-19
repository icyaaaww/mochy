package main

import (
	"encoding/json"
	"reflect"
	"testing"
)

// The composer drops an Enter pressed while the send button is disabled and
// nothing sends it again (M171), so ui.send must not press Enter before the
// button is enabled. The fake page holds the button disabled until the test
// opens a gate; setImmediate runs every pending microtask, so "has not
// pressed yet" is checked without a clock.
func TestSendWaitsForEnabledSendButton(t *testing.T) {
	out := runNode(t, `'use strict'
const ui = require(process.env.DRIVER + '/ui.cjs')
const log = []
let open
const gate = new Promise((r) => { open = r })
const page = {
  getByRole(role, opts) {
    if (role === 'textbox') {
      return { async fill(text) { log.push('fill ' + text) }, async press(key) { log.push('press ' + key) } }
    }
    return { async waitFor() { log.push('wait ' + role + ' ' + JSON.stringify(opts)); await gate; log.push('enabled') } }
  },
}
;(async () => {
  const sent = ui.send(page, 'hello')
  await new Promise((r) => setImmediate(r))
  const before = log.slice()
  open()
  await sent
  console.log(JSON.stringify({ before, after: log }))
})()
`)
	var got struct{ Before, After []string }
	if err := json.Unmarshal(out, &got); err != nil {
		t.Fatalf("output %q: %v", out, err)
	}
	wait := `wait button {"name":"发送消息","disabled":false}`
	if want := []string{"fill hello", wait}; !reflect.DeepEqual(got.Before, want) {
		t.Errorf("before the button is enabled: %q, want %q (Enter must not be pressed yet)", got.Before, want)
	}
	if want := []string{"fill hello", wait, "enabled", "press Enter"}; !reflect.DeepEqual(got.After, want) {
		t.Errorf("after: %q, want %q", got.After, want)
	}
}
