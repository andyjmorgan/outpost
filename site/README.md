# Agent Outpost public site

The landing page and documentation for agentoutpost.app build as static HTML. The web console runs separately at https://dash.agentoutpost.app/.

From this directory, use Node.js 22.12 or later and run:

```sh
npm ci
npm run dev
```

Run `npm run build` to generate `dist/`. Run `npm run preview` to serve the production build locally. Build from the Agent Outpost repository so the site can reuse the product marks in `web/public/`. Serve `dist/` with directory indexes enabled so each documentation URL opens its own HTML file.

The landing page is `src/pages/index.astro`. Add guides under `src/content/guides/` with a title, navigation label, group, order and description. The build generates the guide URLs, contents lists and sidebar from these files.

Desktop downloads come from the release catalog in R2 (`desktopCatalogURL` in `src/config.ts`), which the desktop workflow updates after each desktop release. The home page's `DesktopDownloads` component reads it in the browser, so a desktop release needs no site change. Until it loads, or when it can't, every download goes to the GitHub list of `desktop-*` releases. The package labels live in the component; a package the catalog doesn't list is left out. The catalog's format is `internal/desktoprelease` in the repository. The desktop guide links to this download section so package URLs have one source.

The iPhone and iPad app is on the [App Store](https://apps.apple.com/us/app/agent-outpost/id6842008701). Homepage actions use `appStoreURL` in `src/config.ts`; guide links use the same canonical listing. These links are separate from the desktop release catalog. Keep native feature checks tied to the installed build.

## Production

Cloudflare Workers Static Assets serves `dist/` on the exact host `agentoutpost.app`. The console has its own deployment at `dash.agentoutpost.app`. To test the same asset routing locally, run `npm run build` followed by `npm exec -- wrangler dev --local`.

The **Public site** GitHub Actions workflow builds the site and validates the Worker on pull requests. Merging changes to the site or its shared product marks into `main` deploys the Worker. To redeploy, run the workflow manually on `main`.

Set the repository Actions variable `CLOUDFLARE_ACCOUNT_ID` and secret `CLOUDFLARE_API_TOKEN`. Scope the token to Workers Scripts Write on the hosting account and Workers Routes Write and Zone Read on the `agentoutpost.app` zone.
