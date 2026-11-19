// Every flow, in run order. Kept apart from run.cjs so the list can be read
// without a browser (the allow-list ratchet test dumps it).
'use strict'

const FLOWS = [
  ...require('./flows_chat.cjs'),
  ...require('./flows_list.cjs'),
  ...require('./flows_actions.cjs'),
  ...require('./flows_branch.cjs'),
  ...require('./flows_settings.cjs'),
  ...require('./flows_cloud.cjs'),
  ...require('./flows_channels.cjs'),
  ...require('./flows_devices.cjs'),
  ...require('./flows_resilience.cjs'),
  ...require('./flows_long.cjs'),
  ...require('./flows_chaos.cjs'),
]

// forMode is the flows a mode runs: a flow with modes only in those, the
// rest everywhere.
const forMode = (mode) => FLOWS.filter((f) => !f.modes || f.modes.includes(mode))

module.exports = FLOWS
module.exports.forMode = forMode
