# Outpost iOS: open questions

Questions for the owner. Each is mirrored in `99 Agent Exchange` in the spec folder. The handover's known blockers (§4) are listed in `00 Start Here/Outpost iOS - Open Questions` and aren't repeated here.

## Open

1. **Bundle id.**
   - I need one before the Keychain service name (`<bundle id>.outpost`) and the app target are fixed.
   - Proposal: `com.andyjmorgan.outpost`. Tell me if you want something else.
2. **The four extra Plex faces.** Can I download IBM Plex Sans Italic and SemiBold Italic, and Mono SemiBold and Italic? They're OFL-licensed and about 200 KB each, from the IBM/plex GitHub releases. Until then they are synthesised, matching the web.
3. **App icon.** Mine is built from the SVG, following the spec's construction. It needs a designer's eye before release.
4. **swift-markdown.** Can I add Apple's swift-markdown (cmark-gfm) package, as the Markdown note prescribes? It's a download from GitHub. The in-house parser covers the common blocks until then, but footnotes, HTML and autolinks need the real one.
