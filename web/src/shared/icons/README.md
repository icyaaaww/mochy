# Application icons

Import ordinary interface icons from `@/shared/icons`. The familiar export names keep usage stable while this module owns the artwork choices.

- Default: Hugeicons free Stroke Rounded, with its native 1.5 stroke.
- Conversation (`MessageCircle` / `MessageSquare`): MingCute `chat-1-line`, adapted in `ConversationIcon.vue` to native 24px coordinates and a 1.5 stroke.
- Navigation (`MessageSquare`, `Cloud`, `Server`, `Settings`): preserve the original artwork proportions. Cloud/server grow uniformly by 4%; conversation moves up 0.5px and cloud down 0.275px in the 24px viewBox for optical alignment. Each outline/fill pair shares its contour and optical adjustment. These adjustments belong to `ConversationIcon.vue` and `navigationArtwork.ts`; callers only choose size and state. `filled` selects solid artwork with transparent detail cutouts; the default stays outlined.
- Send: Phosphor `paper-plane-tilt`, fixed Regular weight.
- Thinking: `Lightbulb` uses Hugeicons `bulb-charging`; `LightbulbOff` uses `lightbulb-off`; `LightbulbAuto` (auto thinking) adds a drawn A to the native `bulb-charging` paths, aligned with its bottom baseline.
- `CheckSquare`: Hugeicons `square-check-big` box, open at the top-right corner; screenshot selection slots in the animated corner and mark.
- Markdown: md-editor injects Lucide icons into code blocks and mermaid by default; every `MdPreview` passes `markdownIcons` to replace them.
- No Lucide. An Agent is drawn with `AgentSymbol`, not a generic bot icon.

Handcrafted `AgentSymbol` and its wrench/eye motion, agent avatars, inline status SVGs, and brand artwork remain owned by their existing components. Do not route these through the default library.

The MingCute path is adapted locally; its stroke and scaling changes are recorded in `public/third-party-icons.txt`. That file includes the MIT and Apache 2.0 notices and is distributed with the application.
