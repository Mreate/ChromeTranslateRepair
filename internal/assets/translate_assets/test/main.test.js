"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const mainSource = fs.readFileSync(path.resolve(__dirname, "../js/element/main.js"), "utf8");

function createContext(document, fetchImpl) {
  return vm.createContext({
    console,
    document,
    fetch: fetchImpl || function () {
      throw new Error("fetch should not be needed for this test");
    },
    setTimeout,
    clearTimeout,
    AbortController,
    URLSearchParams,
  });
}

test("TranslateService is callable, singleton-backed, and exposes every required method", async () => {
  const context = createContext({
    documentElement: {
      lang: "en",
      getAttribute(name) {
        return name === "lang" ? "en" : null;
      },
    },
  });
  vm.runInContext(mainSource, context, { filename: "main.js" });

  const Service = context.google.translate.TranslateService;
  assert.equal(typeof Service, "function");
  const constructed = new Service();
  const called = Service();
  assert.ok(constructed instanceof Service);
  assert.ok(called instanceof Service);
  assert.notEqual(constructed, called);
  assert.equal(Service.getInstance(), Service.getInstance());

  const methods = [
    "isAvailable",
    "getSupportedLanguages",
    "getPageLanguage",
    "setClickThrough",
    "translatePage",
    "restore",
    "isTranslating",
    "setCheckVisibility",
  ];
  for (const method of methods) {
    assert.equal(typeof Service[method], "function", `static ${method}`);
    assert.equal(typeof constructed[method], "function", `instance ${method}`);
  }

  assert.equal(Service.isAvailable(), true);
  assert.equal(constructed.isAvailable(), true);
  assert.equal(constructed.isTranslating(), false);
  assert.equal(constructed.setClickThrough(true), true);
  assert.equal(constructed.setClickThrough(false), false);
  assert.equal(constructed.setCheckVisibility(true), true);
  assert.equal(constructed.setCheckVisibility(false), false);

  const language = await new Promise((resolve, reject) => {
    Service.getPageLanguage((error, value) => {
      if (error) reject(error);
      else resolve(value);
    });
  });
  assert.equal(language, "en");
});

test("main.js announces readiness to Chromium after exposing TranslateService", () => {
  const context = createContext({ documentElement: {} });
  let elementLoadCalls = 0;
  context.cr = {
    googleTranslate: {
      onTranslateElementLoad() {
        elementLoadCalls += 1;
        assert.equal(typeof context.google.translate.TranslateService, "function");
        assert.equal(context.google.translate.TranslateService.isAvailable(), true);
      },
    },
  };

  vm.runInContext(mainSource, context, { filename: "main.js" });

  assert.equal(elementLoadCalls, 1, "Chromium must create its translation library");
});

test("getSupportedLanguages fetches and caches the local language list", async () => {
  const languages = {
    sl: { auto: "Detect language", en: "English" },
    tl: { en: "English", "zh-CN": "Chinese (Simplified)" },
  };
  const requests = [];
  const context = createContext({ documentElement: {} }, async (url, options) => {
    requests.push({ url, options });
    return {
      ok: true,
      status: 200,
      async json() {
        return languages;
      },
    };
  });
  vm.runInContext(mainSource, context, { filename: "main.js" });
  const Service = context.google.translate.TranslateService;

  const first = await new Promise((resolve, reject) => {
    Service.getSupportedLanguages((error, value) => {
      if (error) reject(error);
      else resolve(value);
    });
  });
  const second = await new Promise((resolve, reject) => {
    Service.getInstance().getSupportedLanguages((error, value) => {
      if (error) reject(error);
      else resolve(value);
    });
  });

  assert.equal(first, languages);
  assert.equal(second, languages);
  assert.equal(requests.length, 1);
  assert.equal(requests[0].url, "https://translate.googleapis.com/translate_a/l?client=te_lib");
  assert.equal(requests[0].options.method, "GET");
});
