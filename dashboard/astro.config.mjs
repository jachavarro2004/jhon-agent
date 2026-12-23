import { readFileSync, writeFileSync } from "node:fs";
import { defineConfig } from "astro/config";

// Astro prints the doctype in capitals. `jhon audit --html` has always begun
// with the lower-case one and its callers match that first line, so the build
// writes it back the way src/pages/index.astro spells it.
const lowerCaseDoctype = {
  name: "jhon-lower-case-doctype",
  hooks: {
    "astro:build:done": ({ dir }) => {
      const page = new URL("index.html", dir);
      writeFileSync(page, readFileSync(page, "utf8").replace(/^<!DOCTYPE html>/, "<!doctype html>"));
    },
  },
};

// Go serves the existing unbundled CSS and JS and the runtime palette.
export default defineConfig({ output: "static", integrations: [lowerCaseDoctype] });
