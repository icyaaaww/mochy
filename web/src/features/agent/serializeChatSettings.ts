import type { ChatRunSettings } from './types'
import type { RunAgentInput } from '@/shared/types'

export function serializeChatSettings(settings: ChatRunSettings): RunAgentInput['forwardedProps'] {
  const { mode, model, thinking, agent, systemPrompt, agentConfig } = settings
  return {
    ...(mode ? { mode } : {}),
    ...(model ? { model } : {}),
    ...(thinking !== undefined ? { thinking } : {}),
    ...(agent ? { agent } : {}),
    ...(systemPrompt !== undefined ? { system_prompt: systemPrompt } : {}),
    ...(agentConfig
      ? {
          agent_config: {
            system_prompt: agentConfig.system_prompt,
            tools: [...agentConfig.tools],
            skills: [...agentConfig.skills],
          },
        }
      : {}),
  }
}
