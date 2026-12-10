# BitHop Design Direction

Design Read: Interactive developer workbench and public demo for recruiters and backend engineers, in a warm retro 8-bit hardware-workbench pixel style, dial ENERGY 2 / RHYTHM 3 / MOTION 2.

## Identity

- **Product Name:** BitHop (8-bit pixel aesthetic paired with HTTP redirect hops)
- **Visual Character:** Sunlit 1990s hardware workbench in light mode (warm cartridge beige, dark ink borders, hard 4px stepped offset shadows) with a CRT Night Shift dark mode toggle.
- **Identity Motif:** Stepped pixel-art workbench props (blinking server rack LEDs, hopping data packet relay, steaming coffee mug, sweeping telemetry radar, animated token-bucket gate) rendered with crisp SVG pixel geometry (`shape-rendering="crispEdges"`) and discrete `steps()` animations.

## Dials

- **ENERGY:** 2 (Balanced: expressive retro pixel workbench chrome without sacrificing dense operational readability)
- **RHYTHM:** 3 (Varied: asymmetric 60/40 hero workbench, full-width decision table, 2-column interactive burst lab, 65/35 live telemetry stream + canvas chart, and editorial 2-column architecture brief)
- **MOTION:** 2 (Purposeful stepped pixel sprites + hover/press micro-shifts, with an explicit header `FX: ON/OFF` pause control and full `prefers-reduced-motion: reduce` support)

## Color Palette (WCAG AA Verified)

Limit: 2 core colors (Signal Teal, Cartridge Amber) + 1 deliberate accent (Arcade Vermilion) + warm neutrals.

### Light Mode (Sunlit Pixel Desk)
- `--bg`: `#F3EFE4` (warm paper/cartridge casing; avoids sterile white)
- `--surface`: `#FFFDF7` (elevated card surface)
- `--surface-inset`: `#E6DFCF` (recessed hardware bay)
- `--ink`: `#1B1917` (15.26:1 on `--bg`, 17.23:1 on `--surface`)
- `--ink-muted`: `#524B42` (7.48:1 on `--bg`, 8.45:1 on `--surface`)
- `--teal`: `#0D6E5B` (6.07:1 on `--surface`, live healthy / L1 cache hit)
- `--amber`: `#964B00` (6.25:1 on `--surface`, warnings / origin fallback)
- `--accent`: `#C83E2B` (4.94:1 with `#FFFDF7` text, primary CTA & HTTP 429 block)

### Dark Mode (CRT Night Shift)
- `--bg`: `#17161B` (warm CRT charcoal)
- `--surface`: `#222029`
- `--surface-inset`: `#121116`
- `--ink`: `#F2ECE0` (15.30:1 on `--bg`, 13.66:1 on `--surface`)
- `--ink-muted`: `#B8B0A0` (7.47:1 on `--surface`)
- `--teal`: `#4CD4A9` (8.65:1 on `--surface`)
- `--amber`: `#F2B649` (8.85:1 on `--surface`)
- `--accent`: `#F0644F` (5.69:1 with `#17161B` text)

## Typography

- **Display & Pixel Readouts:** `Silkscreen` (Google Fonts) for the `BITHOP` wordmark, section headings, pixel buttons, and numeric counters to establish authentic 8-bit character without hurting body legibility.
- **Body & Controls:** `IBM Plex Sans` for clear forms, tables, and architecture notes.
- **Code, URLs, Latency:** `IBM Plex Mono` for short codes, HTTP headers, and microsecond latency figures.

## Decision Rationale (R-31)

- **Hard offset pixel shadows (`4px 4px 0`)** instead of blur shadows: reinforces crisp pixel hardware geometry and distinguishes interactive panels from recessed bays.
- **Zero border-radius (`0px` to `2px`)**: matches 8-bit pixel corners and avoids pill-on-everything defaults.
- **Idle pixel prop animations**: explicitly requested by the product owner; paired with a persistent `FX: ON/OFF` pause button in the top bar and `prefers-reduced-motion: reduce` so users control continuous motion.
- **Real data only**: all counters, latency charts, rate-limit headers, and benchmark rows come directly from live Go runtime state or measured local runs, with explicit empty states before traffic arrives.
