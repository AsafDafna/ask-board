---
name: ask-board
description: One plain page where agent sessions leave questions for one person to answer.
colors:
  ground: "#E9E9EE"
  surface: "#FFFFFF"
  card: "#FFFFFF"
  label: "#111113"
  muted: "#55555A"
  sep: "#D4D4D9"
  line: "#B4B4BA"
  fill: "#EBEBF0"
  tag: "#DEDEE3"
  tag-ink: "#444448"
  blue: "#007AFF"
  ink: "#0062CC"
  btn: "#0062CC"
  btn-hover: "#0052AA"
  on-btn: "#FFFFFF"
  tint: "#EAF2FE"
  tint-muted: "#3F5470"
  red: "#C70016"
  red-on-tint: "#C70016"
  hover: "rgba(118, 118, 128, 0.1)"
  sel: "#B3D7FF"
  edge: "rgba(0, 0, 0, 0.09)"
  ground-dark: "#000000"
  surface-dark: "#1E1E20"
  card-dark: "#2C2C2E"
  label-dark: "#FFFFFF"
  muted-dark: "#B0B0B6"
  sep-dark: "#46464A"
  line-dark: "#626267"
  fill-dark: "#18181A"
  tag-dark: "#434346"
  tag-ink-dark: "#E2E2E6"
  blue-dark: "#0A84FF"
  ink-dark: "#409CFF"
  btn-dark: "#0A6CFF"
  btn-hover-dark: "#0A5FE0"
  on-btn-dark: "#FFFFFF"
  tint-dark: "#263C54"
  tint-muted-dark: "#C3D3E6"
  red-dark: "#FF6961"
  red-on-tint-dark: "#FF8A84"
  hover-dark: "rgba(0, 0, 0, 0.18)"
  sel-dark: "#3F638B"
  edge-dark: "rgba(255, 255, 255, 0.12)"
typography:
  headline:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "22px"
    fontWeight: 700
    letterSpacing: "-0.01em"
  title-lg:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "20px"
    fontWeight: 700
    lineHeight: 1.25
    letterSpacing: "-0.01em"
  title:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "17px"
    fontWeight: 600
  body-strong:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "15px"
    fontWeight: 600
    lineHeight: 1.3
  body:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "15px"
    fontWeight: 400
    lineHeight: 1.4
  input:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "16px"
    fontWeight: 400
  small:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "13px"
    fontWeight: 400
  tag:
    fontFamily: "system-ui, -apple-system, Helvetica Neue, sans-serif"
    fontSize: "12px"
    fontWeight: 600
  code:
    fontFamily: "ui-monospace, SF Mono, Menlo, monospace"
    fontSize: "13px"
rounded:
  code: "4px"
  tag: "5px"
  control: "8px"
  group: "10px"
  dot: "50%"
spacing:
  hair: "2px"
  xs: "4px"
  sm: "8px"
  md: "12px"
  lg: "16px"
  xl: "20px"
  page-end: "24px"
  text-column: "34px"
  column-max: "640px"
  target: "44px"
components:
  button-primary:
    backgroundColor: "{colors.btn}"
    textColor: "{colors.on-btn}"
    typography: "{typography.body-strong}"
    rounded: "{rounded.control}"
    padding: "0 20px"
    height: "44px"
  button-primary-hover:
    backgroundColor: "{colors.btn-hover}"
  button-primary-disabled:
    backgroundColor: "{colors.tag}"
    textColor: "{colors.muted}"
  button-quiet:
    textColor: "{colors.ink}"
    typography: "{typography.body}"
    rounded: "{rounded.control}"
    padding: "0 12px"
    height: "44px"
  button-quiet-hover:
    backgroundColor: "{colors.hover}"
  option:
    backgroundColor: "{colors.card}"
    textColor: "{colors.label}"
    rounded: "{rounded.control}"
    padding: "9px 12px 9px 14px"
    height: "44px"
  option-picked:
    backgroundColor: "{colors.tint}"
    textColor: "{colors.label}"
  tag-recommended:
    backgroundColor: "{colors.tag}"
    textColor: "{colors.tag-ink}"
    typography: "{typography.tag}"
    rounded: "{rounded.tag}"
    padding: "2px 6px"
  input-note:
    backgroundColor: "{colors.fill}"
    textColor: "{colors.label}"
    typography: "{typography.input}"
    rounded: "{rounded.control}"
    padding: "10px 12px"
  grouped-list:
    backgroundColor: "{colors.surface}"
    rounded: "{rounded.group}"
  card-open:
    backgroundColor: "{colors.card}"
    rounded: "{rounded.group}"
  message-you:
    backgroundColor: "{colors.tint}"
    rounded: "{rounded.group}"
    padding: "8px 12px"
  message-agent:
    backgroundColor: "{colors.fill}"
    rounded: "{rounded.group}"
    padding: "8px 12px"
---

# Design System: ask-board

## Overview

**Creative North Star: "The Plain Standard"**

The page looks like one of Apple's own apps (Mail, Reminders, Settings), with a little more contrast than Apple's defaults. Decoration draws the eye away from the question, so the system has no metaphor and no signature ornament. The craft is in contrast, spacing, whole-pixel type and complete states.

The page is one column, at most 640 px wide, and it is the same in a 380 to 480 px side panel and on a 390 px phone. Content sits in white grouped lists with 10 px corners on a grey ground. One blue marks what waits and what acts. Red means only that something failed. An open question lifts out of its list as a card with a soft shadow, and in the waiting list its whole session lifts with it. More than one card can be open; everything else is flat.

Light and dark follow `prefers-color-scheme`. Dark mode is a true black ground with dark grey rows, a lighter open card, and the dark-mode blues. Nothing moves except a short colour change on buttons.

**Key Characteristics:**
- Grey ground, white grouped lists, 10 px corners, hairline separators inset to the text column.
- One blue for waiting dots, the picked option, links, Send and the focus ring.
- Red only for failure.
- System font in whole-pixel sizes; weight and size carry the hierarchy, not colour.
- One kind of drop shadow: the open card.
- Marks (checks, chevron, empty-state check) are drawn with CSS borders, never glyphs or emoji.

## Colors

A neutral grey system with one blue and one red, each tuned for 4.5:1 text contrast in light and dark.

### Primary
- **System Blue** (`blue`): the mark colour. Waiting dots, the picked option's ring and check, the logo tile and the 2 px focus ring. Never used for text at small sizes in light mode.
- **Deep Link Blue** (`ink`): blue text. Quiet buttons, the waiting count and the hover colour of Not sent titles.
- **Send Blue** (`btn`, hover `btn-hover`): the fill of the one primary button, with white text (`on-btn`).
- **Picked Tint** (`tint`, secondary text `tint-muted`): the ground of the picked option and of your own messages in a thread.

### Secondary
- **Failure Red** (`red`, on the tint `red-on-tint`): Not sent rows (a 1 px inner ring and the reason line), the Not sent section title, failed statuses and error lines under forms.

### Neutral
- **Grouped Grey** (`ground`): the page ground, also the `theme-color` of the browser bar.
- **Row White** (`surface`): grouped lists, notices, the empty state and Not sent rows.
- **Card White** (`card`): open cards, options and the key form. Same as `surface` in light; one step lighter in dark.
- **Near Black** (`label`): primary text.
- **Secondary Grey** (`muted`): session names, ages, metadata, answered titles, placeholders, disabled quiet buttons.
- **Separator Grey** (`sep`): 1 px row separators and table borders.
- **Option Edge** (`line`): the 1 px border of option rows and thin scrollbars.
- **Well Grey** (`fill`): the note box, the key input, agent messages, code and table headers.
- **Tag Grey** (`tag`, text `tag-ink`): the Recommended tag and the disabled Send button.
- **Hover Wash** (`hover`): the hover ground of quiet buttons and options, on pointer devices only.
- **Edge Line** (`edge`): the hairline ring around an open card.
- **Selection Blue** (`sel`): text selection.

### Named Rules
**The One Blue Rule.** Blue means "waits for you" or "acts". It is never decoration, never a heading colour and never a background larger than a button or a picked option.

**The Red Is Failure Rule.** Red appears only when something failed: a message not sent, a failed status, an error line. A warning, a count or an emphasis is never red.

**The Paired Scheme Rule.** Every colour token has a light and a dark value. A new colour is not done until both exist and every text pair is 4.5:1 or more on its ground.

## Typography

**Display Font:** none; the system font carries every role.
**Body Font:** system-ui (San Francisco on Apple devices), with -apple-system, Helvetica Neue and sans-serif as fallbacks.
**Label/Mono Font:** ui-monospace (SF Mono, Menlo), for code content only.

**Character:** the native font of the devices the page runs on, so the page reads like a system app. The page's content policy also allows no outside fonts.

### Hierarchy
- **Headline** (700, 22px, -0.01em): the bar title "Ask board" and the waiting count number.
- **Title Large** (700, 20px, 1.25, -0.01em): project names above each grouped list.
- **Title** (600, 17px): section titles (Not sent, Answered, Later), the empty-state title, and the open question's title (with -0.01em).
- **Body Strong** (600, 15px, 1.3): question titles in rows, project names inside Answered (in secondary grey), labels of filled buttons and of Turn on alerts.
- **Body** (400, 15px, 1.4): question bodies, messages, options, session names (in secondary grey).
- **Input** (400, 16px): text in the note box and the key input; 16 px stops iOS from zooming on focus.
- **Small** (400, 13px): ages, metadata lines, statuses, message headers, tables and code blocks.
- **Tag** (600, 12px): the Recommended tag only.

### Named Rules
**The Whole Pixel Rule.** Sizes are whole pixels from the ramp above (22, 20, 17, 16, 15, 13, 12). No fluid or fractional sizes.

**The Weight Not Colour Rule.** Hierarchy comes from size and weight in near black, with secondary grey for context. Titles are never italic and never uppercase, and at rest only the Not sent section title has a colour, the failure red.

**The Tabular Numbers Rule.** Counts, ages, option numbers and tables use tabular figures.

## Layout

One centred column, at most 640 px wide, with 16 px side padding. There are no width breakpoints: the same layout serves the 380 to 480 px side panel, the 390 px phone and wide windows. The top bar holds the logo tile, the title and the count on one line, at least 52 px tall.

Spacing steps are 2, 4, 8, 12, 16 and 20 px, with 24 px at the page end. Groups sit 12 px apart; a section like Answered starts about 20 px below the last group. Inside rows, padding is 9 to 10 px vertical and 16 px at the end.

**The Text Column Rule.** Inside a grouped list, the text starts 34 px from the row's start edge: the 14 px inset, a 10 px dot and a 10 px gap. Session names, question bodies, images and the separator line all align to this 34 px column, so separators start under the text, not under the dot.

**The 44 Pixel Rule.** Every control (buttons, options, row heads, the Later fold, the Answered groups, the note box) is at least 44 px tall.

All spacing uses logical properties (`inline-start`, `block-end`) so Hebrew text in `dir="auto"` mirrors correctly.

## Elevation & Depth

Flat by default, with tonal layers: grey ground, white rows, and in dark mode a lighter grey for the open card. Only an open card has a drop shadow, with a 1 px edge ring: the whole session of a waiting question, or the one question in Answered and Later. Inner 1 px rings (`box-shadow: inset`) draw the Not sent outline and thicken the picked option's border; they are lines, not elevation.

### Shadow Vocabulary
- **Open Card** (`box-shadow: 0 0 0 1px var(--edge), 0 1px 2px rgba(0,0,0,0.07), 0 6px 20px rgba(0,0,0,0.10)`; dark `0 1px 2px rgba(0,0,0,0.4), 0 8px 24px rgba(0,0,0,0.55)`): an open card, lifted out of its grouped list with 12 px of space above and below.

### Named Rules
**The Lifted Card Rule.** Only an open card casts a shadow. Lists, notices, buttons and the empty state stay flat.

## Shapes

Soft, small, consistent corners. Grouped lists, cards, notices, messages and the empty state use 10 px. Buttons, options, inputs, code blocks and images use 8 px. The Recommended tag uses 5 px and inline code 4 px. A grouped list rounds only its outer corners; when a question opens, the rows above and below its card round their cut edges so the list splits cleanly around the card.

Circles appear only as marks: the 10 px waiting dot and the 36 px empty-state disc. Checks and the fold chevrons are drawn with two CSS borders and a rotation.

**The No Pill Rule.** No control or tag has a fully rounded end. A button is 8 px, a tag is 5 px.

## Components

### Buttons
Plain and native: one filled button per form, everything else is blue text.
- **Shape:** gently rounded (8px), at least 44 px tall.
- **Primary (Send, Unlock, Send again):** Send Blue fill, white 15 px semibold text, 20 px side padding (16 px in Not sent rows). Send shows the picked option ("Send: hello"), cut with an ellipsis after 14em.
- **Hover / Focus:** a darker blue on hover, on pointer devices only. Focus is the global 2 px System Blue ring with a 2 px gap.
- **Disabled:** Tag Grey fill with secondary grey text.
- **Quiet (Later, Close, Dismiss, Copy, Turn on alerts):** no fill, Deep Link Blue text, 12 px side padding; a grey wash on hover. Later and Close sit at the end of the action row, Send at the start. Dismiss follows Send again, and Copy ends the draft's first line. Turn on alerts is the only semibold one and stands alone in a notice.

### Chips
- **Recommended tag:** Tag Grey ground, dark grey 12 px semibold text, 5 px corners, 2 px by 6 px padding. It sits at the end of an option row. It is the only tag.

### Cards / Containers
- **Grouped list:** Row White, 10 px outer corners, rows split by a 1 px separator inset to the 34 px text column. In the waiting list, the session name stands once above its questions, in secondary grey; each row has the dot, the title and the age. In Answered and Later, the session and the age sit under the title, on the row's last line, in 13 px secondary grey.
- **Row focus:** a row head draws the 2 px blue focus ring inset (offset -2px), so the ring stays clear of the session name above. The focused row hides its separator line, so the line does not paint over the ring.
- **Open card:** Card White, 10 px corners, the edge ring and the shadow. Holds the session name, then the open question: 17 px title, body, draft, thread, options, note box and actions. In the waiting list it also shows the age, and it holds the session's other questions.
- **Not sent row:** Row White with a 1 px red inner ring, the answer line, the red reason and its own Send again and Dismiss.
- **Notice:** a Row White strip, 10 px corners, secondary grey text or one quiet button.
- **Empty state:** Row White, centred, a grey disc with a drawn check, a 17 px title and one secondary line.

### Inputs / Fields
- **Style:** Well Grey fill, no border, 8 px corners, 10 px by 12 px padding, 16 px text. The note box grows with its content from 64 px to 200 px.
- **Focus:** the global 2 px blue ring with a 2 px gap; the caret is Deep Link Blue.
- **Error:** a red line under the form; the field itself does not change.

### Navigation
- **Top bar:** the 28 px blue logo tile with a white tray mark drawn in CSS, "Ask board" in 22 px bold, and at the end the count in 22 px bold Deep Link Blue with "waiting for you" in secondary grey. There are no links or tabs.
- **Later fold:** a 44 px row with the 17 px section title, a blue dot and "N new" when an agent wrote after Later, the count at the end and a drawn chevron that turns down when open.
- **Answered group:** the same 44 px fold row for each project, with the project name in 15 px semibold secondary grey, its count and the chevron. Folded when the page loads.

### Options
Full-width rows, one per answer choice, 8 px apart.
- **Default:** Card White, 1 px Option Edge border, 8 px corners, the option number in secondary grey, the text, then the Recommended tag if any.
- **Picked:** a 2 px System Blue ring (border plus inner ring), Picked Tint ground, semibold text, near-black number and a drawn blue check at the end.
- **Hover:** the grey wash, on pointer devices, unpicked options only.

### Draft
A text that the owner reviews before it goes out, set apart from the agent's words: Card White with a 1 px Option Edge border and 10 px corners, 16 px side padding, between the question body and the thread. "Draft" in 15 px semibold with a quiet Copy button at the end, then To and Subject with their labels in secondary grey, then the text at line height 1.5 with its own line breaks, 12 px between its blocks, links in underlined Deep Link Blue, and tables as in a question body, then one 44 px row per file: the name in Deep Link Blue, the size in 13 px secondary grey at the end. 1 px separators split the parts.

### Thread and receipt
Messages are 10 px rounded bubbles in one column, 8 px apart: yours on Picked Tint, the agent's on Well Grey, each with a 13 px semibold "You" or "Agent" and the time in secondary grey. Under your message and in Answered rows, the status reads "Sending…", then "Sent" with a small drawn check, or a red failure. A closed question reads "Closed" with the same drawn check, or "Closed · " followed by its send status. In a folded Answered row, the status is 13 px secondary grey at the end of the answer line, also when it stands alone. When that row opens, the thread shows the answer, so the head keeps only a closed question's status. This receipt is the one detail every state must get right.

### Motion
Buttons change colour and background in 120 ms ease-out. Nothing else animates, and nothing animates under `prefers-reduced-motion: reduce`.

## Do's and Don'ts

### Do:
- **Do** use the paired light and dark tokens for every colour; add both values for any new one.
- **Do** keep every text pair at 4.5:1 or more in both schemes, and secondary grey at 5:1 or more on the ground, rows and cards.
- **Do** keep blue for waiting marks, the picked state, links, Send and focus.
- **Do** keep red for failure only.
- **Do** align row text, bodies, images and separators to the 34 px text column.
- **Do** make every control at least 44 px tall and keep 16 px text in fields.
- **Do** draw marks (checks, chevrons, dots) with CSS shapes.
- **Do** use logical properties and `dir="auto"` so Hebrew lines up right; text that sits next to a key or a label ("You:", an option number) follows its parent's direction, so a Hebrew line does not pull away from it.
- **Do** keep motion to colour changes of 150 ms or less, and none under reduced motion.

### Don't:
- **Don't** use a cream or warm page ground; the ground is the cool grey above or true black.
- **Don't** use italic accent words in headlines.
- **Don't** use numbered "01/02/03" labels, small uppercase labels or eyebrow text over headings.
- **Don't** use monospace for labels; monospace is only for code content.
- **Don't** use pill-shaped buttons or tags.
- **Don't** add a themed visual world, a metaphor or decorative ornament; it draws the eye away from the question.
- **Don't** add another drop shadow; only open cards are lifted.
- **Don't** use emoji or text symbols as icons.
- **Don't** load outside fonts or images, use inline styles or set styles from script; the page's content policy blocks them.
- **Don't** use fluid or fractional type sizes.
