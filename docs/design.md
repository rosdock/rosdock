# Design system of the UI

*[Deutsch](design.de.md)*

rosdock has a small design system of its own instead of a CSS framework (architecture D-106 to D-109). It gives people at the start of their homelab a calm, dense UI that looks the same everywhere. Every page is built from the same components; no page builds a box, a table or a button of its own (prompt 9, "Bausteine statt Einzelanfertigung").

## Where things are

| File | Content |
|---|---|
| `web/src/design/tokens.css` | every value: colours, type, distances, radii, heights. Pages and components use only these variables |
| `web/src/design/tokens.test.ts` | checks every pair that text stands on (at least 4.5:1), plus field borders and the focus ring (at least 3:1) |
| `web/src/design/fonts.css` | Inter, Space Grotesk and IBM Plex Mono, served by rosdock itself (D-107) |
| `web/src/design/base.css` | the base: page, headings, links, focus, native fields; `.quiet` for text that only adds to a value, `.lines` for one entry per line |
| `web/src/components/ui/` | the components, tested in `ui.test.ts` |
| `web/patterns.html` | the pattern page (below) |

## Colours

All colours come from the logo. Each has three steps: the mark (symbols, fills), the text (at least 4.5:1 on white and on its tint) and the tint (backgrounds).

| Colour | For | Mark | Text | Tint |
|---|---|---|---|---|
| Navy | main colour, main button, current selection | `#1B4F72` | `#1B4F72`, on amber `#12344B` | `#E6EEF6` |
| Blue | links, notes, focus ring | `#2E86AB` | `#186F91` | `#E3F0F8` |
| Red | errors | `#E4572E` | `#BA3607` | `#FBE4DE` |
| Amber | warnings; as a fill only with text in `#12344B` | `#F2A541` | `#9A5700` | `#FDF0D9` |
| Green | "all fine" | `#539261` | `#3A7548` | `#E6F4E9` |
| Grey | quiet things, page background | `#65747F` | `#5C6A74` | `#EEF1F5` |

Also `--color-grey-track` (`#AAB4BE`): what is not running in the ring (`UiRing`). It is lighter than the other marks on purpose, so that normal eyes tell it from green at once; as it stays below 3:1, the text with the numbers stands beside every ring (D-114).

**Charts** (D-174) have colours of their own for their lines, `--chart-1` to `--chart-4`, taken in this order and never cycled: blue `#2B99BF` (the hue of the logo blue, which itself is too pale and too dark for lines), violet `#6F3CBC`, orange `#C95C03`, magenta `#99095C`. Each reaches 3:1 on white, and every pair stays apart for colour blind eyes too (checked over all pairs with the validator of the data viz method). A fifth series is a chart of its own. The states of the containers take the colours of the states, as in `UiRing`. Grid lines are `--chart-grid` (the colour of the borders), axes, limits and their names `--chart-axis` (the muted text). A chart always has a legend from two series on, a tooltip for mouse, tap and keyboard, and its values as a table, which a button in its head shows in its place, so that no value hangs on colour alone.

A state always shows a symbol and a word (`UiBadge`), never colour alone. In dense tables from 640 px on the word may move into the hint (`UiTip`) when every state has a symbol of its own, such as the state and the health of a container as two tiles; on phones the word is always there (D-114).

## Sizes

Body text 14 px, tables and fields too; labels 13 px, page titles 24 px. Distances in steps of 4 px. Controls are 32 px high with a mouse (at least 24 px, WCAG 2.5.8) and 44 px on touch devices: `pointer: coarse` in `tokens.css` sees to it, no page has to. There is one density, no switch.

Pages use the full width beside the navigation, so tables, tiles and the graph get the room of a wide screen. Fields, forms and the summary in the page header keep a readable width of at most 48 rem (`--layout-form-max`); `UiField` sees to it for every field.

## Components

| Component | For |
|---|---|
| `UiPageHeader` | head of every page. `detail` (a host, an agent): a box with a symbol, the state beside the title and a summary in plain words. `list` (hosts, agents): title, short introduction, actions |
| `UiPath` | path above the title of a sub-page ("Hosts / web-01") instead of back links of its own (D-108); `UiPageHeader` shows it through `path` |
| `UiBox` | box with a header bar: title, a quiet note beside it, actions on the right, an explanation below; `flush` for tables and tabs; `part` for one part of a bigger box, without a frame of its own, with a line to the part before (the IP plan below the tabs); the slot `title` takes a title that is more than text (a link, a chip) |
| `UiFacts` | list of facts; a fact without a value is left out (D-110) |
| `UiStat` | number tile with a symbol, a number ("14 / 15") and what it counts; with `to` a link to the list behind it |
| `UiNotice` | notice about one thing: what is the matter (bold), an explanation, the next step as an action |
| `UiBadge` | state with symbol and word; `pill` in heads, `plain` in tables |
| `UiButton` | four kinds: `primary` (the one main action of a view), `secondary`, `quiet` (next to others, in tables), `danger` (destroys or locks out); with `to` a link; without text with `label`. While `busy`, a button with a symbol shows the turning arrow, which stands still with reduced motion (D-143) |
| `UiIconButton` | button with only a symbol beside a row or in the head of a stack: its text is its name and shows as a `UiTip` on hover and on focus (D-142) |
| `UiTable` | table: columns sized to their content, numbers on the right, technical values in monospace, breaks only between words (`wrap`), marked rows; `fixed` gives fixed column widths, so that tables one below the other line up; with `group` a block per group, with a tinted head, a gap between the blocks and a button that folds it, under one table head (D-142); below 640 px cards with the name as title, a column with `action` beside it |
| `UiTabs` | tabs between the views of one thing, with counts, or with a state (symbol and word, such as "1 open") in place of the count; room for a filter on the right |
| `UiFilterBar` | filters above a list, compact side by side, "Reset" at the end |
| `UiTextField`, `UiSelectField`, `UiField` | fields with label, hint and error, tied together for screen readers |
| `UiEmpty` | empty state: what would be here, why it is empty, the first step; with `level` 1 as a whole page (“not found”) |
| `UiCheck`, `UiCheckGroup` | checkbox or radio with label and hint; with `value` a list, without one a yes or no. The box is drawn and as big as a target must be. The group is a `fieldset` whose legend looks like the label of a field, with `inline` side by side |
| `UiChip` | name of a network in its colour, as in the graph (German: Netzplan) and the IP plan; `planned` for a network that does not exist yet (dashed), `button` to select it |
| `UiCode` | code block to copy (a Compose snippet, commands) with its own scroll bar and a button that says “Copied”, to screen readers too |
| `UiLegend` | legend of a picture: a sample and a word per entry; the page draws the sample with the same classes as the picture |
| `UiDetails` | details to open, for what most people do not need every time (technical details, long lists) |
| `UiTextArea` | field for several lines, such as one address per line; in the monospace font with `mono` |
| `UiTip` | hint to a symbol, a pill or a button without a word: shows on hover, on tap and with the keyboard; screen readers read the text in its place. With `focusable` off the focus stays with the button inside (D-114) |
| `UiRing` | small ring: how a whole splits into a few parts, the whole as a number in the middle, gaps between the parts, a small part stays visible. Hidden from screen readers: it always stands in a `UiTip` or beside text with the numbers (D-114) |
| `UiTimeChart` | chart over time (D-174), drawn by uPlot in our design: up to four lines of 2 px in the chart colours, one line alone with a light area below it, a band up to the peaks for 5-minute means, limits as dashed lines with name and number. The axis starts at 0; what was not measured stays a gap with a mark below the axis, a value alone shows as a point. Tooltip with the time and all values for mouse, tap and the arrow keys, legend from two series on, a button in the head shows the values as a table in its place. A range dragged with the mouse is `select`, a swipe on the phone is `shift` |
| `UiStateChart` | the seven states of the containers over time (D-174): a column per stretch, the states stacked in their colours with gaps of the surface. A column shows the minute with the most trouble, never a mean; a mark below the axis shows minutes not measured, also when the gap is shorter than a column. Own SVG, tooltip, legend and table as in `UiTimeChart` |
| `UiSparkline` | small line of the last values for lists (host list, overview): own SVG without axes, broken at gaps, a dot on the newest value; with `area` lightly filled below the line (in the host list, as tall as the row allows). A picture with a name (`label`); the number beside it says the value |
| `UiRangePicker` | the time range of the charts of a page: 1 hour, 24 hours, 7 days or a free range in the chosen time zone, arrows for earlier and later; a range that reaches now follows the time |
| `UiChartTip` | the tooltip of the charts: the time, then key, name and value of every series, the value strong |
| `UiCodeField` | field for a one-time code: a row of boxes, one digit each, as wide as the other fields; underneath one single input, so that pasting and password managers work (D-114) |
| `StackHead`, `RowActions` | the head of a Compose stack in a table grouped by stack: name, facts, actions at the end; and the two symbols of a stack or an image on the page *Updates*, each in its own place, so that they line up (D-142) |
| `ContainerState` | state and health of a container in a table: from 640 px two tiles, each with a symbol of its own, the words in a `UiTip`; on phones a `UiBadge` with the words. Built from `UiTip` and `UiBadge`, it lives beside the pages in `components/` (D-114) |
| `FindingList` | a list of findings: the level with symbol and word, title, code, where, since when, what it means and what to do, a line on the left in the colour of the level; *Hide* asks for the reason in a `UiDialog`, a hidden finding shows where and why it was hidden. On the page *Findings*, in the tab of a host and on the page of a container; it lives beside the pages in `components/` (D-122) |
| `UpdateState` | the update state of an image: a `UiBadge` with symbol and word (*Update available*, *Upgrade to 1.28*, *Pulled, not restarted*, …), with `reason` the cause of a failed check below it. In the tables of the updates and of all images, in the list of containers and on the page of a container; it lives beside the pages in `components/` (D-129) |
| `TriggerMark` | who started something: a symbol and a word for *manual*, *through the API* or *automatic*; in the audit log and on the page *Updates* (D-143). It lives in `components/` |
| `UiDialog` | dialog above the page: title and close at the top, content, buttons at the foot with the main one on the right. Escape and close send `close`, the page decides. A form names its `id` in the `form` attribute of the button at the foot |

A missing component is added here, with a test and on the pattern page, not built inside a page. A page that needs something different gives the component a property for it.

## Pattern page

The pattern page shows the host page of the approved draft built from the components, a list page and every component on its own. It never goes into the image (D-109):

```sh
cd web
npm run dev            # then http://localhost:5173/patterns.html
npm run build:patterns # builds it alone into dist-patterns/
```

## Checks of HTML, CSS and the actions

Besides ESLint and the tests, two tools check the UI, html-validate and stylelint, and a check makes sure that the tests press every button. A finding fails the CI, like one of ESLint, and stands in the comment "CI-Befunde" of the pull request (job `web-befunde`). Both run without the internet (D-112).

| Check | What | Locally, in `web/` |
|---|---|---|
| html-validate, templates | every `.vue` file (with `html-validate-vue`) and the two HTML entry points; the rules in `web/.htmlvalidate.mjs` | `npm run check:html` |
| html-validate, rendered | the HTML of every state that an end-to-end test reaches, checked each time the page stops changing (`watch` in `e2e/helpers.ts`, `e2e/html.ts`): a finding fails the test. `check.state()` checks a state at once that a test leaves quickly, so that a fast machine does not skip it. Also every page and dialog of the walk in `e2e/screens.spec.ts`, on a desktop and on a phone. In the report a finding counts once, on the first page that shows it | the end-to-end tests; the report with `E2E_HTML_REPORT=reports/html-validate.json` |
| stylelint | CSS files and the `<style>` blocks of the `.vue` files: the standard rules with the exceptions in `web/stylelint.config.js` | `npm run check:css` |
| every action tested | every button of the UI is pressed by some end-to-end test, so its states are checked too (prompt 10); a button whose text comes from the component that uses it, and a deliberate exception, stand with the reason in `web/e2e/action-exceptions.json` | `npm run check:actions` |

A deliberate exception gets a comment with its reason right before the spot: `<!-- [html-validate-disable-next <rule> -- reason] -->` in a template, `/* stylelint-disable-next-line <rule> -- reason */` in CSS.

## Status

G1.1 brings the variables, fonts, base styles (`design/base.css`), components and the pattern page. G1.2 comes in several PRs:

- **Frame and density** (done): top bar with a search field (Ctrl+K), a button for time zone and language (`ZoneMenu.vue`) and signing out; the navigation marks pages below an area too (`src/nav.ts`); on phones Overview, Hosts, Updates, Audit log and “More” at the bottom. Controls are 32 px high with a mouse, 44 px with touch; `base.css` applies to every page.
- **Pages 1** (done): overview, site, host list and machines on the components; the site card names agents that wait to be set up (D-110).
- **Pages 2** (done): the host with head, number tiles, the tabs containers, volumes, images and networks over the full width, below them disk usage, place and system.
- **Pages 3** (done): the container with overview, security, limits, history, networks, mounts and its hidden values.
- **Pages 4** (done): the IP plan of a host as parts of the box below the tabs: hub networks by number, purposes, a planner for a new service, the grid of the stack networks, the way out of the old network, forbidden ranges; with them the components `UiCheck`, `UiChip`, `UiCode`, `UiLegend` and `UiDetails`.
- **Pages 5** (done): the graph with a toolbar of fields and buttons, the list of narrow screens as a box per stack, details and colour picker in a box beside it; the drawing takes its colours from the variables.
- **Pages 6** (done): the list of agents as a table with a count per state, an agent with its facts, its host and the actions beside them; creating, invites, revoking and muting in dialogs; with them the components `UiDialog` and `UiTextArea`.
- **Pages 7** (done): the repository with its state and the changes from the remote, API tokens as a table with creating in a dialog; the reconfirmation before dangerous actions uses `UiDialog`.
- **Pages 8** (done): settings with a table per area in the same columns, IP plan and graph as forms in boxes, the audit log with a filter bar, a table and filters for every area of the events.
- **Pages 9** (done): sign-in and the problem page in the shared frame `AuthFrame.vue` with the language as a select field, “not found” as an empty state, the search with its own styles from the variables (its own dialog, because the search field is its head).
- **Close** (done): `web/src/styles.css` is gone, `design/base.css` is the only global style sheet; the time tooltip and the update message have styles of their own. Links are blue (`--color-blue-text`), the focus ring is 2 px everywhere. Review `docs/security/reviews/G1.md`. After the review: pages use the full width instead of at most 80 rem.
