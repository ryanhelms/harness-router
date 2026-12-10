---
type: Reference
title: Harness Router Brand Kit
description: Confluence logo marks, icon dimensions, Helms Midnight/Cobalt/Signal/Frost color tokens, and variable typeface specifications.
status: stable
tags: [brand, design, icons, typography]
generated:
  by: plugin-forge/0.4.0
  at: "2026-12-10T22:40:00Z"
stale_after: "2027-06-10T00:00:00Z"
---

# Harness Router brand kit

Confluence is the Harness Router logo. Three cobalt paths converge on one exit. Signal orange marks the active inlet.

`One-page brand guide` (`brand/harness-router-brand-guide.pdf`) · `Guide preview` (`brand/harness-router-brand-guide.png`)

## Choose a logo

| Placement | Artwork | Minimum display width |
| --- | --- | --- |
| Header or toolbar | `Horizontal on dark` (`brand/logos/horizontal-on-dark.svg`) · `Horizontal on light` (`brand/logos/horizontal-on-light.svg`) | 220 px |
| Cover, slide or centered layout | `Stacked on dark` (`brand/logos/stacked-on-dark.svg`) · `Stacked on light` (`brand/logos/stacked-on-light.svg`) | 176 px |
| Compact placement with the product name nearby | `Symbol` (`brand/logos/symbol.svg`) | 64 px |
| Browser tab or small shortcut | `Favicon SVG` (`brand/icons/favicon.svg`) · `Multi-size ICO` (`brand/icons/favicon.ico`) | 16 px |

The names `on-dark` and `on-light` identify the intended background. SVGs and PNGs in `logos/` are transparent. Each includes a clear margin of approximately one ribbon thickness. Preserve this margin when placing the artwork next to text or an edge.

The color and single-color masters each have a matching PNG. Horizontal PNGs are 1600 px wide, stacked PNGs are 1200 px wide, and symbol PNGs are 1024 px wide. Use the black or white master for one-color production. All SVG lettering is drawn as paths.

## Icons and sharing

| Asset | Size | File |
| --- | --- | --- |
| Avatar | 1024 × 1024 | `PNG` (`brand/icons/avatar-1024.png`) · `SVG` (`brand/icons/avatar.svg`) |
| App icons | 192 × 192 and 512 × 512 | `192 px` (`brand/icons/app-icon-192.png`) · `512 px` (`brand/icons/app-icon-512.png`) |
| Apple touch icon | 180 × 180 | `PNG` (`brand/icons/apple-touch-icon.png`) |
| Favicon | 16, 32 and 48 px | `ICO` (`brand/icons/favicon.ico`) · `16 px` (`brand/icons/favicon-16.png`) · `32 px` (`brand/icons/favicon-32.png`) · `48 px` (`brand/icons/favicon-48.png`) |
| Square signature | 1024 × 1024 | `PNG` (`brand/social/signature-square.png`) · `SVG` (`brand/social/signature-square.svg`) |
| Link preview | 1200 × 630 | `PNG` (`brand/social/link-preview.png`) · `SVG` (`brand/social/link-preview.svg`) |

The square avatar keeps the symbol inside a circular crop. The favicon has wider gaps between the inlets so the branch structure holds at small sizes. The wordmark in the wide link preview also fits a centered square crop.

## Color and typography

| Color | sRGB | Use |
| --- | --- | --- |
| Midnight | `#0A0E18` | Dark surface and lettering on light |
| Cobalt | `#2F5BFF` | Routing paths |
| Signal | `#FF7A1A` | Active inlet |
| Frost | `#EEF1F8` | Light surface and lettering on dark |

`CSS custom properties` (`brand/palette/colors.css`) · `Importable GPL swatches` (`brand/palette/confluence.gpl`)

The kit includes the three supporting variable typefaces and their original licenses.

| Role | Typeface |
| --- | --- |
| Headings | `Space Grotesk` (`brand/type/space-grotesk/SpaceGrotesk-Variable.ttf`) |
| Body copy | `Geist` (`brand/type/geist/Geist-Variable.ttf`) |
| Code and technical labels | `Geist Mono` (`brand/type/geist-mono/GeistMono-Variable.ttf`) |

The font files match the upstream Google Fonts snapshot. [Source tree](https://github.com/google/fonts/tree/1179807583d55291a13604e30b6affd988d08bb4/ofl)

The logo uses its own vector lettering. For an image that serves as the product label, use the alternative text “Harness Router.” If the adjacent text already names the product, use an empty alternative for the decorative logo.

See also [Harness Router Overview](../getting-started/overview.md) and [CLI, MCP Tools & Configuration Reference](cli-and-mcp.md).
