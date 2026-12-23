import assert from "node:assert/strict";
import { readdirSync, readFileSync } from "node:fs";

const output = new URL("../dist/", import.meta.url);
assert.deepEqual(readdirSync(output), ["index.html"], "only generated HTML belongs in dist");
const page = readFileSync(new URL("index.html", output), "utf8");
assert.ok(page.startsWith("<!doctype html>"), "jhon audit --html begins with the lower-case doctype");
const tags = [
  '<link rel="stylesheet" href="app.css">',
  '<link rel="stylesheet" href="palette.css">',
  '<script type="module" src="app.js"></script>',
];
for (const tag of tags) assert.equal(page.split(tag).length, 2, `offline audit needs exactly one ${tag}`);
assert.ok(page.indexOf(tags[0]) < page.indexOf(tags[1]), "the server's palette overrides fallbacks");
assert.equal(page.match(/<script\b/g)?.length, 1, "no inline or hydration scripts");
assert.doesNotMatch(page, /<style\b|_astro\//, "no inline or hashed assets");
