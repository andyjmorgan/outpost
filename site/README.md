# Agent Outpost public site

The landing page and documentation for agentoutpost.app build as static HTML. The web console runs separately at https://dash.agentoutpost.app/.

From this directory, use Node.js 22.12 or later and run:

```sh
npm ci
npm run dev
```

Run `npm run build` to generate `dist/`. Run `npm run preview` to serve the production build locally. Build from the Agent Outpost repository so the site can reuse the product marks in `web/public/`. Serve `dist/` with directory indexes enabled so each documentation URL opens its own HTML file.

The landing page is `src/pages/index.astro`. Add guides under `src/content/guides/` with a title, navigation label, group, order and description. The build generates the guide URLs, contents lists and sidebar from these files.
