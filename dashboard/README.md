# Dashboard page

Astro owns the static shell in `src/pages/index.astro`. The existing
`app.js` handles hash routes, keyboard controls and JSON reads, and
`app.css` supplies the rose-ink layouts. See [the dashboard contract](CONTRACT.md).
There are no Astro client components or remote assets. Start with the dashboard
unit and browser-entry tests: `node --test dashboard/test/*.test.mjs` from the
repository root.

## Build and packaging contract

To regenerate the dashboard from a clean checkout, use Node.js 22.12 or
later and run from the repository root:

```sh
npm ci --prefix dashboard --include=dev
npm run build --prefix dashboard
```

`npm ci` installs the dependencies from `dashboard/package-lock.json`. The
build generates and checks only `dashboard/dist/index.html`. To check that
regeneration reproduces the committed output, run
`git diff --exit-code -- dashboard/dist/index.html`. Keep the generated HTML
in the same commit as source changes that affect it: pack and sync build
from `git archive` and do not run Node or npm for the dashboard.

Once those inputs are present, a Go-only build is enough:

```sh
go build -trimpath -buildvcs=false -o build/jhon ./engine/cmd/jhon
```

`dashboard/embed.go` embeds the three static files. `jhon dashboard` serves
only the following asset routes; it does not read dashboard files from disk:

| Served URL | Build input |
|---|---|
| `/` | `dashboard/dist/index.html` |
| `/app.css` | `dashboard/app.css` |
| `/app.js` | `dashboard/app.js` |
| `/palette.css` | Existing Go-generated response (loaded after `app.css`) |

`jhon audit --html` uses the same embedded files. The inliner in
`engine/internal/entry/dashboard/page.go` replaces the generated page's
exact `app.css`, `palette.css` and `app.js` tags (one of each) with inline
styles, script, and audit data so the exported page needs no server.
The old `dashboard/index.html` remains a test fixture, not a build input.
Astro source and npm package files are not served.
