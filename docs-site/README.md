# docs-site

The documentation site for `xianyu-cli`, built with Fumadocs on Next.js and
exported to GitHub Pages at `https://xianyu.micr.dev` by
`.github/workflows/pages.yml`.

Search runs in the browser against the generated `/api/search` index, and
`/llms.txt` is generated during the build, so the published site needs no
running server. `scripts/sync-assets.mjs` copies `scripts/install.sh`, the three
brand SVGs from `.github/assets` and the clips from `images/demos` into `public/`
before every build, so `/install.sh`, the nav logo and `/demos/*.gif` can never
serve a stale copy.

```bash
npm ci
npm run dev            # http://localhost:3000/docs
npm run typecheck
npm run build
npm start              # serve the static export at http://localhost:3000/docs/
npm run test:links     # build first; checks every internal link and asset
```

`npm start` needs Python 3. `npm ci` runs `fumadocs-mdx` through `postinstall`
to generate the content types before typechecking or building. CI uses Node.js
22.

## The command reference stays truthful

`lib/reference.json` holds the usage line and the own flags of every documented
command, read from `bin/xianyu --help`. The MDX pages import it through the
`<Usage>` and `<Flags>` components, so a flag table cannot drift from the code.

```bash
make build
node scripts/gen-reference.mjs          # rewrite lib/reference.json
node scripts/gen-reference.mjs --check  # what CI runs; fails on drift
```

To document a new command, add it to the `commands` list in
`scripts/gen-reference.mjs`, regenerate, and add a page under
`content/docs/reference/` that uses the two components.

## Theme

The palette is sampled from the logo: gold `#f7be27`, cream `#fade8c`, brown
`#211008` and white. Gold on white is 1.70:1, so light mode uses a dark gold
`#8a5f00` (5.65:1) for links, inline code and the active nav item. Dark mode
uses the gold itself (11.5:1 on the page ground) with brown text on top of it.

Dark mode is the default and ignores the OS preference
(`enableSystem: false`). The nav toggle still switches to light, and the choice
is remembered. The two wordmark files swap on the `.dark` class rather than on a
media query, so a manual switch shows the right one.

`app/icon.png`, `app/apple-icon.png`, `app/opengraph-image.png` and
`public/favicon.ico` are rendered from `.github/assets/xianyu-cli-icon.svg`.
`public/` gets its copies of the three logo files from `sync-assets.mjs`, so the
nav and the site always show the same art as the README.

## Deploy

GitHub Pages with `build_type: workflow`, the same shape as the sibling sites.
The repository's Pages settings hold the custom domain `xianyu.micr.dev`, and a
`CNAME` record points at `microck.github.io`. No token is needed beyond the
workflow's own `GITHUB_TOKEN`, and `pages: write` plus `id-token: write` are the
only permissions it uses.
