# Theme Regression Testing Checklist

## Core UI Elements
- [ ] Navigation & Layout
  - [ ] Sidebar background and borders
  - [ ] Toolbar buttons and icons
  - [ ] Panel dividers and shadows
- [ ] Chat Interface
  - [ ] User message bubbles (primary background)
  - [ ] AI message bubbles (card background)
  - [ ] Input area borders and focus states
  - [ ] Streaming cursor visibility
- [ ] Vue Flow Canvas
  - [ ] Control buttons (zoom, fit, lock)
  - [ ] Minimap background and nodes
  - [ ] Edge labels and backgrounds

## Markdown Rendering
- [ ] Text Elements
  - [ ] Paragraphs and headings (h1-h6)
  - [ ] Bold, italic, and links
  - [ ] Blockquotes with left border
- [ ] Code
  - [ ] Inline code background
  - [ ] Code block syntax highlighting
  - [ ] Copy button visibility
- [ ] Lists & Tables
  - [ ] Ordered and unordered lists
  - [ ] Task checkboxes (checked/unchecked)
  - [ ] Table borders and alternating rows
- [ ] Media
  - [ ] Images with rounded corners
  - [ ] Horizontal rules

## Mermaid Diagrams
- [ ] Sequence Diagrams
  - [ ] Actor boxes (fill and stroke)
  - [ ] Message lines and arrows
  - [ ] Labels and text
- [ ] Flowcharts
  - [ ] Node shapes (rect, circle, diamond)
  - [ ] Edge paths and labels
  - [ ] Subgraph backgrounds
- [ ] Class Diagrams
  - [ ] Class boxes and dividers
  - [ ] Relationship lines
- [ ] State Diagrams
  - [ ] State nodes and transitions
  - [ ] Start/end markers
- [ ] Gantt Charts
  - [ ] Grid lines and labels
  - [ ] Task bars and text
- [ ] ER Diagrams
  - [ ] Entity boxes
  - [ ] Relationship lines
- [ ] Pie Charts
  - [ ] Slice colors and labels
  - [ ] Legend text

## Testing Flow
1. [ ] Light mode - complete all checks above
2. [ ] Dark mode - complete all checks above
3. [ ] System preference toggle - verify instant switch
4. [ ] Page refresh - no flash of wrong theme

## Known Issues
<!-- Document any edge cases or known limitations -->

