# Eino Claude adapter local fix

Source: github.com/cloudwego/eino-ext/components/model/claude v0.1.26.
Original Apache-2.0 license is retained. Production sources, module metadata and upstream tests are copied unchanged except for one fix in Stream and the Config.MaxRetries setting (both marked in claude.go's header).

Stream concatenated initial empty chunks in its worker using the outer named err return value. Returning from Stream concurrently writes that value too. The worker now uses its own err_ variable, matching the adjacent chunk conversion and final concatenation paths.

Reproduced by the existing provider race tests TestClaudeWireRequestMarksCacheBreakpoints and TestClaudeShrinksOutputToWindow. No released newer version or fix on upstream main was available when inspected on 2026-10-21. Remove this local replacement once a verified upstream version includes the same fix.

Config.MaxRetries (a Mochy addition, direct Anthropic API only) passes option.WithMaxRetries to the SDK client, which otherwise retries twice on 408, 409, 429, 5xx and connection errors. Mochy sends each model request through one egress binding that allows a single round trip, and retries at the call level itself; the pinned adapter has no other way to turn the SDK's retries off. Remove it with the replacement when an upstream version offers the setting.
