"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const assetRoot = path.resolve(__dirname, "..");

const mainSource = fs.readFileSync(path.join(assetRoot, "js/element/main.js"), "utf8");

function runElement(context) {
  const source = fs.readFileSync(path.join(assetRoot, "element.js"), "utf8");
  vm.runInNewContext(source, context, { filename: "element.js" });
}

test("element.js initializes the namespace and requests the exact CSS and JavaScript assets", () => {
  const calls = [];
  const context = {
    google: { translate: { existing: "preserved", _const: { existingConstant: true } } },
    cr: {
      googleTranslate: {
        onLoadCSS(url) {
          calls.push(["css", url]);
        },
        onLoadJavascript(url) {
          calls.push(["javascript", url]);
        },
      },
    },
  };

  runElement(context);

  assert.equal(context.google.translate.existing, "preserved");
  assert.equal(typeof context.google.translate._const, "object");
  assert.equal(context.google.translate._const.existingConstant, true);
  assert.deepEqual(calls, [
    ["css", "https://translate.googleapis.com/translate_static/css/translateelement.css"],
    ["javascript", "https://translate.googleapis.com/translate_static/js/element/main.js"],
  ]);
});

test("the Chromium loader chain reaches onTranslateElementLoad exactly once", () => {
  const calls = [];
  const context = vm.createContext({
    fetch() { throw new Error("fetch should not be needed for the readiness handshake"); },
    document: {
      documentElement: {
        lang: "en",
        getAttribute(name) { return name === "lang" ? "en" : null; },
      },
    },
    cr: {
      googleTranslate: {
        onLoadCSS(url) { calls.push(["css", url]); },
        onLoadJavascript(url) {
          calls.push(["javascript", url]);
          vm.runInContext(mainSource, context, { filename: "main.js" });
        },
        onTranslateElementLoad() {
          calls.push(["ready"]);
          assert.equal(typeof context.google.translate.TranslateService, "function");
          assert.equal(context.google.translate.TranslateService.isAvailable(), true);
        },
      },
    },
  });

  const elementSource = fs.readFileSync(path.join(assetRoot, "element.js"), "utf8");
  vm.runInContext(elementSource, context, { filename: "element.js" });

  assert.deepEqual(calls, [
    ["css", "https://translate.googleapis.com/translate_static/css/translateelement.css"],
    ["javascript", "https://translate.googleapis.com/translate_static/js/element/main.js"],
    ["ready"],
  ]);
});

test("the stylesheet is local, dependency-free, and limited to translation UI classes", () => {
  const css = fs.readFileSync(path.join(assetRoot, "css/translateelement.css"), "utf8");
  assert.doesNotMatch(css, /@import/i);
  assert.doesNotMatch(css, /url\s*\(/i);
  assert.match(css, /\.goog-text-highlight/);
  assert.match(css, /\.goog-te-banner-frame/);
});
