---
name: design-pass
description: Review an HTML file, web app, app codebase or live website for AI-slop, design/UX issues, motion, security and legal risks, then report grouped findings with actions and apply fixes on request. Use on "design pass", "unslop", "review my site/UI", "check this HTML".
---

# design-pass

Audit a UI target, report grouped findings with concrete actions, then fix what the user picks.
Detailed rules are in the reference sections below — read only the sections relevant to the target and focus.

| Section | Covers | Report group |
|---|---|---|
| [Ref: Security, cost & legal risks](#ref-security-cost--legal-risks) | secrets, RLS, rate limits, AI cost caps, privacy, GDPR, dark patterns | 🔴 Security & Legal |
| [Ref: UX bugs, states & polish](#ref-ux-bugs-states--polish) | double submit, layout shift, validation, empty states, progress, polish features | 🟠 UX bugs / 🟢 Polish |
| [Ref: Unslop](#ref-unslop) | AI-look tells, AI copy phrases, unslop process | 🟡 Unslop |
| [Ref: Visual rules](#ref-visual-rules) | typography, buttons, radius, borders, shadows, OKLCH, dark mode, mobile | 🟡 Visual |
| [Ref: Color](#ref-color) | accent principle, reference palettes | 🟡 Visual |
| [Ref: Motion & animation](#ref-motion--animation) | easing, durations, scale, animation rules, effects catalog | 🟡 Motion / 🟢 Polish |
| [Ref: UX laws & psychology](#ref-ux-laws--psychology) | UX laws, engagement effects, creative direction | rationale + 🟢 ideas |

## Phase 1 — Clarify (max 5 questions, one message)
Skip questions the context already answers. Ask:
1. What is it and who is it for? (product, audience, goal of the page)
2. Focus: everything, or specific areas (design, unslop, UX, security/legal, motion)?
3. Brand constraints: existing colors/fonts/style that must stay?
4. Where are the users (EU/DE, US, …)? Does it handle accounts, payments, AI calls, kids, SMS?
5. Stack, and may I edit files afterwards?
If the user says "just go", use defaults: full review, keep brand, EU/DE, read-only until asked.

## Phase 2 — Inspect
Pick the mode by target:
- **HTML file / codebase:** read the HTML/CSS/JS/components. Use grep for the "Check" patterns in the references (gradients, `100vh`, `scale(0)`, `transition: all`, `fonts.googleapis`, key prefixes, `placeholder` without `label`, …). For codebases, look at tokens/theme files, global CSS, shared components (Button, Input, EmptyState, Toast) first — one fix there fixes many places.
- **Live website:** use a browser tool if available. Take screenshots at desktop (1440) and mobile (390) width, read page text, check console errors and network requests (third-party fonts/trackers, exposed keys in JS bundles, OG tags). Try key interactions: submit forms (empty/invalid), hover/press, theme toggle, reload in dark mode, slow states.
- **Screenshot only:** visual + copy rules only; say that code/security checks were not possible.
Always render or screenshot HTML if possible — many visual rules need eyes, not just code.

Rules:
- Every finding must cite evidence: `file:line`, selector, URL, or screenshot region. No evidence → don't report it.
- Don't invent problems to fill groups. An empty group is fine — say "nothing found".
- Rules marked "(added standard)" come from WCAG/OWASP, not the clips — still valid, label them normally.

## Phase 3 — Report
In the user's language, technical terms in English. Order by severity. Number findings globally so the user can pick them.

```
## design-pass: <target>
**Overall:** <1–2 sentences: biggest problem + biggest opportunity>

### 🔴 Security & Legal
1. **<Area>: <problem>** — <evidence>. → <action>. (`SEC1`)

### 🟠 UX bugs
2. ...

### 🟡 Unslop & Visual
3. **Hero: AI-slop** — purple gradient, eyebrow + tagline, 3-col feature grid (`index.html:12–80`). → cut eyebrow/tagline, make product name huge, palette from Ref: Color. (`U1 U6 U7`)

### 🟢 Polish ideas
n. ...

**Quick wins:** <3 findings with best effort/impact ratio>
**Next:** "fix all", "fix 🔴", "fix 1, 3, 7", or "only report".
```
Group findings by **area** (Hero, Nav, Forms, Pricing, Auth, Backend…) inside each severity, merge duplicates, and keep each finding to 1–2 lines. Cap Polish at ~7 ideas, pick the highest impact.

## Phase 4 — Fix (only on request)
- Fix in severity order (🔴 first). Secrets: tell the user to **rotate** leaked keys — moving them is not enough.
- Prefer fixing tokens/shared components over individual instances.
- Keep the brand; don't redesign beyond the selected findings. Signature effects (motion catalog): max one, with `prefers-reduced-motion` fallback.
- After fixing: re-check the touched findings, list what changed per finding number, and what's left.
- Legal findings: implement technical fixes (self-host fonts, consent gating), but say that texts like privacy policy/Impressum need the owner's real data and ideally legal review.

---

# Reference sections

## Ref: Security, cost & legal risks

Not legal advice. Report as "risk to verify", name the regulation, never quote fine amounts as certain (clip numbers are illustrative). Jurisdiction matters → ask where users are (EU/DE → GDPR/TTDSG/Impressum; US → CCPA, COPPA, TCPA, state laws).

### Secrets & backend
| ID | Risk | Check | Fix |
|---|---|---|---|
| SEC1 | API keys in frontend | grep client code/bundles/HTML: `sk-`, `sk-ant-`, `sk_live_`, `AIza`, `ghp_`, `xox[bp]-`, `AKIA`, `service_role`, `Bearer `, `apiKey:`, `NEXT_PUBLIC_*KEY`, `VITE_*KEY` with secret values; `.env` committed | move to server/edge function; rotate leaked keys immediately |
| SEC2 | No row-level security | Supabase/Firebase: tables without RLS policies, `anon` key with full access, Firestore rules `allow read, write: if true` | enable RLS, policies per `auth.uid()` |
| SEC3 | OTP/login codes without rate limit (SMS pumping fraud) | SMS/email OTP endpoint without per-IP/per-number limits, no CAPTCHA | rate-limit per IP + number, geo-restrict, CAPTCHA, provider fraud guard |
| SEC4 | No spending limit on hosting/APIs | static site/serverless without budget alerts/caps; public buckets with egress | budget caps + alerts, CDN, rate limits |
| SEC5 | XSS / injection (added standard, OWASP) | `innerHTML`, `dangerouslySetInnerHTML`, `eval`, unescaped user input, SQL string concat | escape/sanitize, parameterized queries, CSP header |
| SEC6 | Missing security headers (added) | no CSP, HSTS, `X-Content-Type-Options`, `frame-ancestors` | set headers |
| SEC7 | Forms without CSRF / server validation (added) | validation only client-side | validate server-side |

### AI cost protection (apps that call LLM APIs)
- [ ] Every AI request checks a **per-user limit** before running (must-have before launch)
- [ ] Limits adjustable without shipping an update (config/dashboard)
- [ ] **Per-IP limit** (against multi-account abuse)
- [ ] **Kill switch** per user (and global)
- [ ] **Hard budget cap** at the provider
- [ ] Daily automated cost check / anomaly alert
- [ ] AI calls only server-side (see SEC1); max tokens set per request
- [ ] Chatbot answers grounded in real policies; disclaimer + no invented commitments (companies were held liable for a chatbot's made-up refund policy)

### Privacy & legal
| ID | Risk | Check | Fix |
|---|---|---|---|
| LEG1 | No privacy policy | no link in footer/app store listing while collecting data/analytics | add privacy policy; app stores require it |
| LEG2 | Google Fonts loaded from Google (EU/GDPR – German court ruling LG München 2022) | `fonts.googleapis.com`, `fonts.gstatic.com` | self-host fonts |
| LEG3 | Other third-party loads before consent | analytics, YouTube embeds, maps, pixels without consent banner | consent management, load after opt-in, privacy-friendly embeds |
| LEG4 | SMS/marketing without consent (US TCPA) | sends texts without explicit opt-in | documented opt-in, STOP handling |
| LEG5 | Children's data (COPPA < 13 US / GDPR-K < 16 EU) | targets kids, no age gate | age gate, parental consent or exclude |
| LEG6 | Biometrics without consent (Illinois BIPA etc.) | face scan / face ID features | explicit written consent, retention policy |
| LEG7 | Impressum missing (DE/AT) | German-facing site without Impressum | add Impressum |
| LEG8 | Fake reviews / fake stats / fake scarcity | see unslop U8, dark patterns | remove; use real, verifiable proof |
| LEG9 | Cookie banner without real reject option | reject hidden/harder than accept | equal-weight accept/reject |
| LEG10 | Accessibility law (EU EAA since 06/2025) for commerce/services | major WCAG failures | fix contrast, labels, keyboard |

## Ref: UX bugs, states & polish

### Common web UX bugs (🟠)
| ID | Bug | Check | Fix |
|---|---|---|---|
| X1 | Double submit | submit button not disabled during request | disable + loading state while pending; server-side idempotency key |
| X2 | Tiny tap targets | interactive elements < 44×44 px (iOS) / 48 dp | enlarge hit area (padding or `::before` inset −8px) |
| X3 | Dark-mode flash on refresh | theme applied after JS hydration | inline `<script>` in `<head>` sets theme class before paint; `color-scheme` meta |
| X4 | Layout shift from images/embeds | missing dimensions | `aspect-ratio` / width+height |
| X5 | Enter doesn't submit | inputs not inside `<form>`, click handlers on div | wrap in `<form onSubmit>`, `button type="submit"` |
| X6 | Anchor under sticky header | — | `scroll-margin-top` |
| X7 | Validation while typing | errors on `input`/`keyup` | validate on `blur`, re-validate live only after first error |
| X8 | Infinite spinner on failure | fetch without catch/timeout | error state + "Retry" button |
| X9 | Toast disappears while reading | auto-dismiss timer | pause on hover/focus; undo action in toast |
| X10 | No link preview | missing `og:title`, `og:image`, `og:description`, `twitter:card` | add Open Graph tags + 1200×630 image |
| X11 | Submenu closes on diagonal mouse move | nested menus | safe triangle (Amazon-style) |
| X12 | Focus invisible / no keyboard nav (added standard) | `outline:none` without replacement | `:focus-visible` style |

### Empty states
Checklist for every list/collection/search view:
- [ ] Not only an illustration (illustration alone = dead end)
- [ ] Headline says **what's missing**
- [ ] One short line: why it's empty + what will appear here
- [ ] **One** primary button, label = verb + noun ("Create project")
- [ ] Tone fits the reason: first use → motivating · cleared list → celebrating · empty search → neutral (+ suggest clearing filters) · error → factual
- [ ] Never shown before loading has finished (no empty-state flash → show skeleton first)

### Loading & progress
- [ ] < 1 s: show nothing
- [ ] ≥ 1 s: spinner/skeleton
- [ ] ≥ 10 s: determinate progress bar
- [ ] > 10 s: allow cancel
- [ ] Slow steps first (fast finish feels shorter)
- [ ] Bar always moves (a still bar looks frozen); never stall near the end
- [ ] Optional: backward-moving stripes (feels ~11 % faster)
- [ ] Say what's happening: "30 of 50 photos"
- [ ] Skeleton loaders match final layout

### Polish features (🟢) — suggest where they fit
Skeleton loaders · optimistic updates (+ rollback on error) · command menu (⌘K) · shortcut hints in tooltips/menus · undo toasts instead of confirm dialogs · stale-while-revalidate caching · pre-rendering/prefetch on hover · blurhash placeholders · view transitions · swipe-to-dismiss sheets · interruptible animations · predictive back (Android) · enlarged hit slop · safe-area insets · one-time-code autofill (`autocomplete="one-time-code"`) · tabular numbers · balanced headlines (`text-wrap: balance`) · continuous corners · idempotency keys for mutations · safe triangle for menus · `autocomplete` attributes on forms · `inputmode` for numeric fields.

## Ref: Unslop

Use when the target "looks AI-made": generic, symmetric, interchangeable. Each rule: **Check** (how to detect) → **Fix**.

### A. Visual slop tells

| ID | Tell | Check | Fix |
|---|---|---|---|
| U1 | Purple/indigo → pink gradients | grep `linear-gradient` with violet/indigo hues (`#6366f1`, `#8b5cf6`, `#a855f7`, `purple`, `indigo`, `violet`); Tailwind `from-purple-*`, `via-*`, `to-pink-*` | Replace with brand palette (see Ref: Color). Max 3 brand colors + neutrals |
| U2 | Glowing backgrounds, blurred blobs, glass everywhere | `filter: blur(` on decorative divs, `box-shadow` with large colored spread, `backdrop-filter` on many cards | Remove decorative glow. Depth via surface contrast, not glow |
| U3 | Pill buttons everywhere | `border-radius: 9999px` / `rounded-full` on most buttons | One consistent button style, radius matched to the system (see Ref: Visual rules, S1) |
| U4 | Stock/generic icons as decoration | Icon in every card header, lucide/heroicons used as filler, emoji bullets | Remove decorative icons; keep only icons that carry meaning. Match stroke to font weight |
| U5 | Giant hero text that says nothing | `h1` > ~5 words of vague promise ("Unlock the power of…") | Headline says **exactly what the product/business does**. Make the key subject (product, person, name) huge instead |
| U6 | Eyebrows + taglines + redundant text | small uppercase label above h1, subheadline repeating h1, badge "✨ New" | Cut eyebrows, taglines, redundant text. One clear focal point |
| U7 | Three-column card grid of features | `grid-cols-3` / 3 sibling cards with icon+title+text | Vary layout: one feature large, others smaller, or a list with real screenshots |
| U8 | Fake social proof | Lorem testimonials, "Trusted by 10,000+", generic avatars, logo walls of fake brands, round-number stats | Remove. Use real customer proof (named, verifiable) or nothing |
| U9 | Centered long paragraphs | `text-align:center` on blocks > 2 lines | Left-align body copy; short lines |
| U10 | Random animations | fade-up on every section, infinite floats, parallax without purpose | Remove; keep motion that explains (see Ref: Motion & animation) |
| U11 | Unnecessary sections | FAQ/feature/CTA repeated, "How it works" with 3 generic steps | Cut sections that don't answer a real user question |
| U12 | No real photos | Only illustrations/abstract 3D/AI images | Real business/product photos. White product backgrounds → `mix-blend-mode: multiply` |
| U13 | Inconsistent spacing | Mixed arbitrary paddings (13px, 22px, 37px) | Use a spacing scale (4/8-based) |
| U14 | Missing basics | No visible contact details, unclear nav, no page headings | Add visible contact, simple nav (≤ 5–7 items), clear page heading per page |

### B. Copy slop (AI-sounding text)

Flag words/phrases (case-insensitive) in visible text:
`This matters`, `Why X matters`, `dependable`, `quietly`, `genuinely`, `steady`, `practical`, `thoughtful`, `meaningful`, `well beyond`, `builds trust`, `modest`, `reflects`, `broader`, `polished`, `crowded`, `manageable`, `signals`, `at its core`, `often called`, `no single`, `the result is`, `looking ahead`, `together these`, `what comes next`, `in plain terms`, `a real difference`, `the good news is`, `just as important`, `rather than simply`, `especially valuable`, `adds another layer`, `more than X, it's Y` / `not just X, it's Y`.
Also typical: `unlock`, `elevate`, `seamless`, `empower`, `supercharge`, `game-changer`, `in today's fast-paced world`, em-dash chains, triads ("fast, simple, and powerful").

**Fix:** concrete, specific copy: what it is, for whom, the number/fact. Short, left-aligned. Buttons = verb + noun.

### C. Unslop process (for a hero/landing page)
1. Cut: eyebrows, taglines, redundant text, decorative icons.
2. Decide the ONE thing the eye should see first → make it huge (name, product, photo).
3. Add one memorable signature interaction tied to the subject (e.g. cursor reveal, scroll into the product). One, not five.
4. Loading/intro: if assets are heavy, an intentional intro sequence (sequenced reveal: hero first, rest animates in after).
5. Palette: neutrals + ONE accent used once, big.
6. Proof: real photos, real customers, specific service descriptions, visible contact.

### D. Severity guidance
- Fake reviews/stats → **🔴 also legal risk** (misleading advertising) – report under Security/Legal too.
- Copy slop & visual slop → 🟡 Unslop.

## Ref: Visual rules

Each rule: ID · rule · **Check** · **Fix**. Report violations with file:line or selector.

### Typography
| ID | Rule | Check | Fix |
|---|---|---|---|
| T1 | Don't center long paragraphs | `text-align:center` on text blocks > 2 lines | `text-align:left` |
| T2 | Body text regular weight; if everything is bold nothing stands out | body/p `font-weight ≥ 500`; > ~30 % of text bold | 400 for body, bold only for emphasis |
| T3 | Headlines tighter line-height than body | h1–h3 `line-height ≥ 1.4` | headings 1.05–1.25, body 1.5–1.7 |
| T4 | Labels/buttons in sentence case, not Title Case | "Create New Project" | "Create new project" |
| T5 | Align mixed text sizes on baseline | flex rows with mixed sizes using `align-items:center` | `align-items:baseline` |
| T6 | Stacked text: gap ≈ height of the smaller text | label/value stacks with big or zero gap | gap ≈ smaller font-size × line-height |
| T7 | Headings: more space above than below | `margin-top ≤ margin-bottom` on headings | e.g. `margin: 2em 0 0.5em` |
| T8 | Balanced headlines | multi-line h1/h2 with orphan word | `text-wrap: balance` (body: `text-wrap: pretty`) |
| T9 | Tabular numbers where numbers change/compare | tables, counters, prices, timers | `font-variant-numeric: tabular-nums` |
| T10 | Tables: right-align numbers | numeric `td` left/center aligned | `text-align:right` + tabular-nums |
| T11 | Text on colored backgrounds: tint text, not black | `#000`/black text on saturated bg | darker shade of the bg hue |

### Buttons & forms
| ID | Rule | Check | Fix |
|---|---|---|---|
| B1 | Button text ≈ half the button height | e.g. 14px text in 56px button | font-size ≈ 0.45–0.5 × height |
| B2 | More horizontal than vertical padding | `padding: 12px 12px` | e.g. `10px 16px` (≈ 1.5–2×) |
| B3 | Say what the button does | "Submit", "OK", "Click here" | verb + noun: "Create invoice" |
| B4 | Keep destructive away from primary | Delete next to Save | separate, secondary/ghost style, confirm or undo |
| B5 | Labels above fields, not placeholder-only | `input[placeholder]` without `<label>` | visible `<label>` on top |
| B6 | Landing CTA much bigger than feels normal | primary CTA same size as nav links | larger size, high contrast, accent color |
| B7 | One consistent button style system | > 2–3 distinct primary button styles | primary / secondary / ghost only |

### Shape & spacing
| ID | Rule | Check | Fix |
|---|---|---|---|
| S1 | Concentric radius: inner = outer − padding (− border) | nested rounded elements with equal radius | `inner = outer - padding - border`; e.g. 12 − 1 − 4 = 7. Never below half of outer; if result ≤ 0 → square is OK only with lots of padding |
| S2 | Continuous corners (squircle) for app-like polish | — | `corner-shape: squircle` where supported, else ok |
| S3 | Consistent spacing scale | arbitrary px values | 4/8-based scale, tokens |

### Borders, shadows, depth
| ID | Rule | Check | Fix |
|---|---|---|---|
| D1 | Alpha borders instead of solid hex | `border: 1px solid #e5e5e5` on varied bgs | `rgb(0 0 0 / .08)` light, `rgb(255 255 255 / .1)` dark |
| D2 | Layer several small shadows, not one big | single `box-shadow` with blur ≥ 30px | 2–3 layered: `0 1px 2px rgb(0 0 0/.06), 0 4px 8px rgb(0 0 0/.06), 0 12px 24px rgb(0 0 0/.06)` |
| D3 | Dark mode: depth via lighter surfaces, not shadows | dark theme relying on shadows | elevated surface = slightly lighter bg |
| D4 | Dark mode: tone down brand colors | full-saturation brand color on dark bg | reduce chroma/lightness ~10–20 % |

### Color mechanics
| ID | Rule | Check | Fix |
|---|---|---|---|
| C1 | Tint neutral grays (slightly blue/brand) | pure `#888`, `gray` with 0 saturation | `oklch(60% 0.01 250)` |
| C2 | Same hue across all shades of a color | shade scale with drifting hue | build scale in OKLCH, fixed hue |
| C3 | Use OKLCH instead of HSL for scales | HSL-generated palettes | `oklch()` – perceptually even lightness |
| C4 | Gradients gray in the middle | gradient between complementary colors | `linear-gradient(in oklch, …)` |
| C5 | Contrast (WCAG, added standard) | text contrast < 4.5:1 (body), < 3:1 (large/UI) | adjust lightness |

### Icons & images
| ID | Rule | Check | Fix |
|---|---|---|---|
| I1 | Icon stroke matches font weight | 1px/thin icons next to bold text | stroke-width per text weight |
| I2 | Product shots with white bg | white boxes visible on tinted bg | `mix-blend-mode: multiply` |
| I3 | Reserve image space | `<img>` without width/height/aspect-ratio | `aspect-ratio` or width+height attributes |
| I4 | Blurhash/LQIP placeholders for images | big images popping in | blurred placeholder |
| I5 | Alt text (added standard) | `<img>` without `alt` | meaningful alt, `alt=""` for decoration |

### Layout / mobile
| ID | Rule | Check | Fix |
|---|---|---|---|
| L1 | `100vh` breaks on mobile Safari | `height:100vh` / `h-screen` | `100dvh` (fallback 100vh first) |
| L2 | Safe area insets on mobile/PWA | fixed bars without insets | `padding-bottom: env(safe-area-inset-bottom)` + `viewport-fit=cover` |
| L3 | Fade carousel edges with a mask | hard-cut horizontal scrollers | `mask-image: linear-gradient(to right, transparent, #000 8%, #000 92%, transparent)` |
| L4 | Sticky header hides anchor targets | anchors + `position:sticky` header | `scroll-margin-top: <header height>` |

## Ref: Color

### Core principle
- **Before picking an accent, decide what people should look at first.** The accent goes there.
- **Use the accent once and make it big.** Accent on everything = no accent.
- Structure: 2 base colors (light neutral + dark/brand) + 1 accent. Max 3 brand colors total (+ tinted neutrals).
- Brand fit beats trendy: swap generic purple for the brand's own color (warmth, recognition).

### Checks
| ID | Check | Fix |
|---|---|---|
| P1 | Count distinct saturated hues in CSS/tokens. > 3 brand hues → noisy | Reduce to base + base + accent |
| P2 | Is the accent used on the primary focal point/CTA? | Move accent to the one element that matters |
| P3 | Accent used on > ~4 element types (badges, links, icons, borders, bg…) | Restrict to primary CTA / key highlight |
| P4 | Palette = flat/plain (two low-contrast neutrals, nothing pops) | Add one high-chroma accent complementary or opposing in temperature |
| P5 | Dark mode uses same accent at full chroma | Tone down (see visual-rules D4) |

### Reference palettes (base · base · **accent**) – values read from the clips' frames
| Mood | Base 1 | Base 2 | Accent | Effect |
|---|---|---|---|---|
| Greek summer | Whitewash `#EBE7E2` | Olive Green `#313607` | **Bougainvillea Pink `#D9399C`** | plain → summer |
| Fresh tea | Deep Plum `#3D1219` | Rice White `#F7E9D7` | **Matcha Green `#95CA41`** | → fresh |
| Warm product | Butter Yellow `#FDD77A` | Chocolate `#421E0E` | **Cobalt `#0F41B5`** | flat → focal point pops |
| Architecture | Pink Plaster `#EABAB4` | Oxblood `#5B1513` | **Majorelle Blue `#48369F`** | nice → want to climb |
| Sunrise | Cloud Grey `#B5CEE6` | Navy `#182644` | **Alpenglow Pink `#F57E6F`** | cold → sunrise |
| Playful | Aubergine `#521D36` | Cream `#F8EFDE` | **Optic Yellow `#DBE117`** | serious → fun |
| Travel/sky | Dawn Blue `#86BAED` | Navy `#0C1E3B` | **Tangerine `#EA6B19`** | empty → want to fly |
| Collector | Charcoal `#121212` | Cream `#E6E0D2` | **Violet `#762E93`** | record → collector's edition |
| Holiday | Sand `#DDCAAF` | Rust `#6D2C15` | **Mediterranean Blue `#1393CB`** | dry → holiday |

Pattern: accent is usually **opposite in temperature** to the bases (warm bases → cool accent, cool bases → warm accent) and much higher chroma.

### Color theory vocabulary (for explaining findings)
Simultaneous contrast (same color looks different on different bg) · Tint/Shade/Tone · Hue/Chroma · Gamut (P3 vs sRGB) · Relative luminance (contrast math) · Analogous colors · Abney effect (adding white shifts hue → use OKLCH) · Helmholtz–Kohlrausch (saturated colors look brighter) · Hunt effect (colors look more saturated at higher brightness) · Stevens power law (perceived brightness is non-linear) · Irradiation illusion (light on dark looks bigger → reduce weight of white text on dark) · Chromostereopsis (red/blue side by side vibrate – avoid for text) · Sequential vs diverging scales (data viz) · Increased contrast mode (`@media (prefers-contrast: more)`).

## Ref: Motion & animation

### Rules with checks
| ID | Rule | Check | Fix |
|---|---|---|---|
| M1 | Never scale from 0 | `scale(0)` in keyframes/initial states | start at `scale(0.97)` (+ opacity 0) |
| M2 | Press feedback | buttons without `:active` | `:active { transform: scale(0.97) }` |
| M3 | Enter/exit = ease-out | `ease-in` or `linear` on enter/exit | `ease-out` or custom `cubic-bezier(0.2, 0.8, 0.2, 1)` |
| M4 | Moving on screen = ease-in-out | elements repositioning with ease-out | `ease-in-out` |
| M5 | Keep animations fast | UI transitions > 300 ms | 150–250 ms typical; hover ~100–150 ms |
| M6 | Hover scale ≈ 2 % | `:hover { scale(1.05+) }` | `scale(1.02)` |
| M7 | Animate transform/opacity, not layout props | transitions on `top/left/width/height/margin` | `transform: translate()` |
| M8 | Fix shaky animations | jitter during transform animations | `will-change: transform` (sparingly) |
| M9 | Theme switch fires all transitions | `transition: all` + theme toggle | disable transitions during switch (add class `no-transition` for one frame) |
| M10 | Tooltip delay only for the first | every tooltip delayed | delay first (~400–600 ms), subsequent instant while hovering group |
| M11 | Don't animate keyboard actions & very frequent actions | animations on shortcut-triggered or high-frequency UI | instant |
| M12 | Don't double-animate | panel slides in AND its links animate | animate container only |
| M13 | Hover on a parent that doesn't move | element moving out from under cursor → flicker | put `:hover` on static wrapper |
| M14 | Turn hover off on touch | hover effects sticking on mobile | `@media (hover: hover) and (pointer: fine)` |
| M15 | Popovers grow from their trigger | popover scales from center | `transform-origin` at trigger (Radix: `var(--radix-popover-content-transform-origin)`) |
| M16 | Stepper: slide in direction, don't fade | crossfade between steps | slide left/right by direction |
| M17 | Accordion height auto | jumpy accordion | `interpolate-size: allow-keywords` + transition `height` |
| M18 | Wrong password: shake + red | error only color change | short horizontal shake (~300 ms) + message |
| M19 | Icon swap with blur | hard icon swap | crossfade + `filter: blur(2px)` + slight scale |
| M20 | Springs for gestures/flicks | fixed-duration after drag | spring physics preserving velocity |
| M21 | Rubber-band at scroll/drag ends | hard stop at carousel end | resistance past bounds |
| M22 | Interruptible animations | animation must finish before next input | CSS transitions / springs that retarget |
| M23 | Stagger chained elements | lists appear all at once or one-by-one slowly | 30–60 ms stagger, total < 400 ms |
| M24 | Reduced motion (added standard) | no `prefers-reduced-motion` handling | `@media (prefers-reduced-motion: reduce)` disable non-essential motion |
| M25 | View transitions for page/state changes | hard cuts in SPA nav | View Transitions API |
| M26 | Numbers roll like an odometer / count up | changing KPI jumps | rolling digits with tabular-nums |
| M27 | Arcs & mid-air scale+shadow for drag/move | straight-line drags | slight arc, scale 1.03 + shadow while lifted |
| M28 | Experiment with custom easing | only `ease` everywhere | tune `cubic-bezier` per interaction type |

### Purpose test (apply before adding any effect)
1. Does it explain a change (where something came from/went)?
2. Does it give feedback to an action?
3. Is it used rarely enough not to annoy?
If no to all → remove (also see unslop U10).

### Effects catalog (for "wow"/polish suggestions – suggest max 1 signature effect per page)
Motion-design: zoom through, pop in, liquid transition, count up, particles, mask transition, kinetic typography, shape morph, parallax, glitch, burst, typewriter, motion trail, flip, line draw, overshoot, light sweep, impact shake, shatter, exploded view, text scramble, pixelate, page curl, wave text, cube transition, kaleidoscope, text mask, push transition, variable-font animation, motion path, blinds, repeater, text on a path, stop-motion, wiggle, ping-pong loop, line boil, split screen.
Web showpieces: liquid cursor reveal (fluid sim reveals 2nd image), 3D page flythrough on scroll, object click momentum (physics), particle disintegration of a 3D model, genie scroll, 3D product flip with label swap, hyperspace tunnel of media, click-path mask reveal, cylinder carousel, scroll-driven "build the site" sequence.
Rule: signature effect must relate to the subject (e.g. racing driver → start lights loader, scroll into helmet). Always provide reduced-motion fallback and keep performance (GPU-only props, lazy-load heavy libs).

## Ref: UX laws & psychology

Use to explain *why* a finding matters and to suggest improvements. Don't dump the list; cite only the law that applies.

### UX laws
| Law | Review question |
|---|---|
| Aesthetic-usability effect | Does visual sloppiness make it feel less trustworthy/usable? |
| Law of proximity | Are related items grouped by spacing, unrelated ones separated? |
| Law of common region | Do cards/containers group what belongs together? |
| Law of similarity | Do same-function elements look the same (and different ones differ)? |
| Uniform connectedness | Are connected steps/items visually linked? |
| Law of Prägnanz | Is the layout the simplest possible form? |
| Von Restorff (isolation) | Does the ONE important thing stand out (accent, size)? |
| Serial position effect | Are key items first/last in lists and nav? |
| Zeigarnik effect | Are incomplete tasks shown (progress, checklists) to pull users back? |
| Goal-gradient effect | Is progress toward a goal visible, accelerating near the end? |
| Tesler's law | Is complexity absorbed by the system, not pushed to the user (smart defaults)? |
| Progressive disclosure | Are advanced options hidden until needed? |
| Recognition over recall | Are options visible instead of requiring memory? |
| Cognitive load | How many decisions/elements per screen? Can any be cut? |
| Hick's / Occam's razor | Fewest options & simplest explanation that works? |
| Pareto principle | Are the 20 % most-used features most prominent? |
| Parkinson's law | Do forms/tasks expand unnecessarily (autofill, defaults)? |
| Paradox of the active user | Can users succeed without reading docs/onboarding? |
| Default effect | Are defaults the best choice for most users? |
| Peak-end rule | Is there a delightful peak and a good ending (success state)? |

### Psychology / engagement effects
Variable reward · loss aversion · price anchoring · reciprocity · FOMO · IKEA effect · decoy effect · commitment & consistency · sunk cost · endowed progress (start progress bar > 0) · curiosity gap · framing · loading the trigger · fresh start effect · Tamagotchi effect · scarcity · status · social proof · social currency · identity-based habits.

**Ethics rule:** suggest these only honestly. Fake scarcity, fake timers, fake social proof, manipulative decoys = dark patterns → report as 🔴 legal risk (EU UCPD/DSA, FTC), not as polish.

### Creative direction (optional suggestions)
- **Incongruity resolution:** pair two things that don't belong together, then show why they do (Pac-Man + pizza, Chrome + dinosaur). Use for posters, heroes, 404/empty states.
- **Make it feel cared for:** brand color over generic, credibility up front (awards, real proof), a narrative across screens (e.g. sunrise → sunset across App Store screenshots), one wow element, emphasized key actions.
- **Style references** to propose a direction: Y2K Sony ads, Mexico '68 op art, Patrick Nagel, NASA Graphics Standards Manual, Googie signs, psychedelic pop ads, Dieter Rams/Braun, VHS covers, dark deco, jet-age airline posters, Koichi Sato gradients, Y2K clear plastic, French Open posters, vintage matchbooks, mission control rooms, one-color perfume ads, Italian futurism, annual report covers, '50s Fortune covers, moody corporate futurism.
