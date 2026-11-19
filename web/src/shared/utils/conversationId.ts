// The built-in capability demo lives only in the client.
export const DEMO_CONVERSATION_ID = 'capability-demo'

// A conversation the backend does not know yet (local_*) or never will (the demo):
// nothing about it can be read from or written to the server.
export const isEphemeralConversationId = (id: string): boolean =>
  id.startsWith('local_') || id === DEMO_CONVERSATION_ID
