import { describe, expect, it } from 'vitest'
import {
  MAX_IMAGE_COUNT,
  acceptsImageInput,
  aspectRatioValue,
  countActiveImageParams,
  formatImageParamsSummary,
  getImageCapabilities,
  hasImageParamOptions,
  imageBackgroundLabel,
  imageInputLimit,
  isMultimodalImageModel,
  isPureImageModel,
  maxImageOutputs,
  normalizeRunStartedImageParams,
  outputsImage,
  outputsText,
  sanitizeImageParams,
  supportsAgentTools,
  type ModelCapabilityLike,
} from './imageCapabilities'

const pureImageT2I: ModelCapabilityLike = {
  modalities: { in: ['text'], out: ['image'] },
  supportsTools: false,
  officialImageCapabilities: {
    aspect_ratios: ['1:1', '16:9', '9:16'],
    resolutions: ['1K', '2K'],
    max_n: 4,
    max_input_images: 0,
  },
}

const pureImageI2I: ModelCapabilityLike = {
  modalities: { in: ['text', 'image'], out: ['image'] },
  supportsTools: false,
  officialImageCapabilities: {
    aspect_ratios: ['1:1', '16:9'],
    qualities: ['medium', 'high'],
    backgrounds: ['opaque', 'transparent'],
    max_n: 8,
    max_input_images: 2,
  },
}

const multimodalImage: ModelCapabilityLike = {
  modalities: { in: ['text', 'image'], out: ['text', 'image'] },
  supportsTools: false,
  officialImageCapabilities: {
    aspect_ratios: ['1:1', '4:3'],
    resolutions: ['1K', '4K'],
    max_n: 1,
    max_input_images: 14,
  },
}

const chatToolModel: ModelCapabilityLike = {
  modalities: { in: ['text', 'image'], out: ['text'] },
  supportsTools: true,
}

const textOnlyModel: ModelCapabilityLike = {
  modalities: { in: ['text'], out: ['text'] },
  supportsTools: true,
}

const legacyUnsetModel: ModelCapabilityLike = {}

describe('imageCapabilities', () => {
  it('distinguishes pure image, multimodal image, text-only, and legacy models', () => {
    expect(outputsImage(pureImageT2I)).toBe(true)
    expect(outputsText(pureImageT2I)).toBe(false)
    expect(isPureImageModel(pureImageT2I)).toBe(true)
    expect(isMultimodalImageModel(pureImageT2I)).toBe(false)

    expect(outputsImage(multimodalImage)).toBe(true)
    expect(outputsText(multimodalImage)).toBe(true)
    expect(isPureImageModel(multimodalImage)).toBe(false)
    expect(isMultimodalImageModel(multimodalImage)).toBe(true)

    expect(outputsImage(chatToolModel)).toBe(false)
    expect(outputsText(chatToolModel)).toBe(true)
    expect(isPureImageModel(chatToolModel)).toBe(false)
    expect(isMultimodalImageModel(chatToolModel)).toBe(false)

    expect(outputsImage(legacyUnsetModel)).toBe(false)
    expect(outputsText(legacyUnsetModel)).toBe(true)
    expect(isPureImageModel(undefined)).toBe(false)
  })

  it('determines supportsAgentTools from explicit flag and falls back to text output', () => {
    expect(supportsAgentTools(pureImageT2I)).toBe(false)
    expect(supportsAgentTools(multimodalImage)).toBe(false)
    expect(supportsAgentTools(chatToolModel)).toBe(true)
    expect(supportsAgentTools(legacyUnsetModel)).toBe(true)
    expect(supportsAgentTools({ supports_tools: false })).toBe(false)
    expect(supportsAgentTools({ supports_tools: true })).toBe(true)
    expect(supportsAgentTools({ modalities: { out: ['image'] } })).toBe(false)
  })

  it('computes acceptsImageInput and imageInputLimit respecting MAX_IMAGE_COUNT and empty in defaults', () => {
    expect(acceptsImageInput(legacyUnsetModel)).toBe(true)
    expect(imageInputLimit(legacyUnsetModel)).toBe(MAX_IMAGE_COUNT)

    expect(acceptsImageInput(textOnlyModel)).toBe(false)
    expect(imageInputLimit(textOnlyModel)).toBe(0)

    expect(acceptsImageInput(pureImageT2I)).toBe(false)
    expect(imageInputLimit(pureImageT2I)).toBe(0)

    expect(acceptsImageInput(pureImageI2I)).toBe(true)
    expect(imageInputLimit(pureImageI2I)).toBe(2)

    expect(acceptsImageInput(multimodalImage)).toBe(true)
    expect(imageInputLimit(multimodalImage)).toBe(MAX_IMAGE_COUNT)

    expect(imageInputLimit(undefined)).toBe(MAX_IMAGE_COUNT)
  })

  it('reads camelCase and snake_case capabilities and caps maxImageOutputs at MAX_IMAGE_COUNT', () => {
    const snakeModel: ModelCapabilityLike = {
      official_image_capabilities: { aspect_ratios: ['3:2'], max_n: 6 },
    }
    expect(getImageCapabilities(snakeModel)?.aspect_ratios).toEqual(['3:2'])
    expect(maxImageOutputs(getImageCapabilities(snakeModel))).toBe(MAX_IMAGE_COUNT)
    expect(maxImageOutputs(getImageCapabilities(pureImageI2I))).toBe(MAX_IMAGE_COUNT)
    expect(maxImageOutputs(getImageCapabilities(multimodalImage))).toBe(1)
    expect(hasImageParamOptions(getImageCapabilities(pureImageT2I))).toBe(true)
    expect(hasImageParamOptions(getImageCapabilities(chatToolModel))).toBe(false)
  })

  it('sanitizes image params against declared capabilities and omits empty results', () => {
    const caps = getImageCapabilities(pureImageI2I)
    expect(
      sanitizeImageParams(
        {
          aspect_ratio: '16:9',
          resolution: '4K',
          quality: 'high',
          background: 'transparent',
          n: 6,
        },
        caps
      )
    ).toEqual({
      aspect_ratio: '16:9',
      quality: 'high',
      background: 'transparent',
      n: 6,
    })

    // Exceeds declared max_n: 8 -> omitted rather than silently clamped.
    expect(sanitizeImageParams({ aspect_ratio: '16:9', n: 10 }, caps)).toEqual({
      aspect_ratio: '16:9',
    })

    expect(sanitizeImageParams({ aspect_ratio: '21:9', n: 0 }, caps)).toBeUndefined()
    // A model that declares no image capabilities takes no params: the server refuses any.
    expect(sanitizeImageParams({ aspect_ratio: '16:9' }, undefined)).toBeUndefined()
  })

  it('normalizes RUN_STARTED camelCase and snake_case imageParams without silently clamping n', () => {
    expect(
      normalizeRunStartedImageParams({
        aspectRatio: '16:9',
        resolution: '2K',
        quality: 'high',
        background: 'opaque',
        n: 3,
      })
    ).toEqual({
      aspect_ratio: '16:9',
      resolution: '2K',
      quality: 'high',
      background: 'opaque',
      n: 3,
    })

    expect(
      normalizeRunStartedImageParams({
        aspect_ratio: '4:3',
        n: 6,
      })
    ).toEqual({
      aspect_ratio: '4:3',
      n: 6,
    })

    expect(normalizeRunStartedImageParams(undefined)).toBeUndefined()
    expect(normalizeRunStartedImageParams({})).toBeUndefined()
  })

  it('formats summaries, counts, background labels, CSS aspect ratio, and canonical refs', () => {
    expect(imageBackgroundLabel('transparent')).toBe('透明')
    expect(imageBackgroundLabel('opaque')).toBe('不透明')
    expect(imageBackgroundLabel('custom')).toBe('custom')

    const params = {
      aspect_ratio: '16:9',
      resolution: '2K',
      n: 2,
      quality: 'high',
      background: 'transparent',
    }
    expect(countActiveImageParams(params)).toBe(5)
    expect(formatImageParamsSummary(params)).toBe('16:9 · 2K · high · 透明 · 2张')
    expect(formatImageParamsSummary(undefined)).toBe('')

    expect(aspectRatioValue('16:9')).toBeCloseTo(16 / 9)
    expect(aspectRatioValue(' 9 : 16 ')).toBeCloseTo(9 / 16)
    expect(aspectRatioValue('0:1')).toBe(1)
    expect(aspectRatioValue('invalid')).toBe(1)
    expect(aspectRatioValue(undefined)).toBe(1)
  })
})
