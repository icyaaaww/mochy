// The built-in capability demo lives only in the client.
export const DEMO_CONVERSATION_ID = 'capability-demo'

// The demo is the one conversation the backend never knows: nothing about it can
// be read from or written to the server. (A new conversation is a draft until
// the server names its branch, and a draft is not a conversation.)
export const isEphemeralConversationId = (id: string): boolean => id === DEMO_CONVERSATION_ID
