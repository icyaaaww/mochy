// Names as the providers write them; one the server adds later shows by its own name.
const PROVIDER_NAMES: Record<string, string> = {
  brave: 'Brave',
  deepseek: 'DeepSeek',
  exa: 'Exa',
  firecrawl: 'Firecrawl',
  jina: 'Jina',
  tavily: 'Tavily',
}

export const providerName = (p: string) => PROVIDER_NAMES[p] ?? p
