# Dashboard page

Put browser changes here: `index.html` defines the page, `app.css` styles it, `app.js` renders the data, and `test/` checks the browser behavior. The page reads the JSON described in [the dashboard contract](CONTRACT.md).

The HTTP server and JSON API belong in `engine/internal/entry/dashboard/`, not in the browser. Change the contract when the two sides need to exchange different data. The page stays in its current layout until the Astro rewrite.
