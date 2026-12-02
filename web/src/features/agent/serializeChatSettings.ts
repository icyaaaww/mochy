import type { ChatRunSettings } from './types'
import type { JsonValue, TurnInput } from '@/shared/types'

export function serializeChatSettings(settings: ChatRunSettings): TurnInput['forwardedProps'] {
  const { mode, model, thinking, agent, systemPrompt, agentConfig, imageParams, imageModel } =
    settings
  const hasImageParams = !!imageParams && Object.keys(imageParams).length > 0
  return {
    ...(mode ? { mode } : {}),
    ...(model ? { model } : {}),
    ...(thinking !== undefined ? { thinking } : {}),
    ...(agent ? { agent } : {}),
    ...(systemPrompt !== undefined ? { system_prompt: systemPrompt } : {}),
    ...(hasImageParams ? { image_params: { ...imageParams } as unknown as JsonValue } : {}),
    ...(imageModel ? { image_model: imageModel } : {}),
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
