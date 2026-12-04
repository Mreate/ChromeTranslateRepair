"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const appSource = fs.readFileSync(path.resolve(__dirname, "../app.js"), "utf8");
const htmlSource = fs.readFileSync(path.resolve(__dirname, "../index.html"), "utf8");

class FakeElement {
  constructor(id = "") {
    this.id = id;
    this.hidden = false;
    this.disabled = false;
    this.checked = false;
    this.textContent = "";
    this.className = "";
    this.href = "";
    this.open = false;
    this.listeners = new Map();
  }

  addEventListener(type, listener) {
    if (!this.listeners.has(type)) this.listeners.set(type, []);
    this.listeners.get(type).push(listener);
  }

  click(event = { defaultPrevented: false, preventDefault() { this.defaultPrevented = true; } }) {
    for (const listener of this.listeners.get("click") || []) listener(event);
    return event;
  }
}

function createContext(hash = "#t=one_time_token", confirmResult = true, statusOverride = null) {
  const ids = [
    "theme", "minimize-tray", "autostart", "toggle", "recover", "quit", "status-label", "status-badge",
    "status-description", "address", "address-note", "mode-label", "mode-note", "service-state",
    "service-note", "service-install", "service-start", "service-stop", "service-restart",
    "service-uninstall", "progress", "message", "logs",
  ];
  const elements = new Map(ids.map((id) => [id, new FakeElement(id)]));
  const diagnostics = new FakeElement();
  const brand = new FakeElement();
  brand.href = "/";
  const location = { hash };
  const requests = [];
  const hostMessages = [];
  const hostListeners = [];
  const hostBridge = {
    postMessage(value) { hostMessages.push(JSON.parse(value)); },
    addEventListener(type, listener) {
      if (type === "message") hostListeners.push(listener);
    },
  };
  const context = vm.createContext({
    URLSearchParams,
    location,
    document: {
      documentElement: { dataset: {} },
      getElementById(id) { return elements.get(id); },
      querySelector(selector) {
        if (selector === ".diagnostics") return diagnostics;
        if (selector === ".brand") return brand;
        return null;
      },
    },
    localStorage: { getItem() { return null; }, setItem() {} },
    matchMedia() { return { matches: false }; },
    confirm() { return confirmResult; },
    window: { chrome: { webview: hostBridge }, close() {} },
    setTimeout() {},
    setInterval() {},
    async fetch(url, options) {
      requests.push({ url, options });
      return {
        ok: true,
        status: 200,
        async json() {
          return url === "/api/status" ? (statusOverride || {
            phase: "enabled",
            address: "198.18.0.233:443",
            ip: "198.18.0.233",
            busy: false,
            mode: "local",
            service: { name: "ChromeTranslateRepair", state: "not_installed" },
            autostart: { enabled: false, supported: true },
            capabilities: { toggle: true, recover: true, autostart: true, install: true, start: false, stop: false, restart: false, uninstall: false },
          }) : { logs: "" };
        },
      };
    },
  });
  return {
    context,
    brand,
    location,
    requests,
    hostMessages,
    emitHost(message) {
      for (const listener of hostListeners) listener({ data: JSON.stringify(message) });
    },
  };
}

test("a missing management token shows a recovery message without API requests", () => {
  const { context, requests } = createContext("");
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  assert.equal(requests.length, 0);
  assert.match(context.document.getElementById("message").textContent, /管理令牌已丢失/);
  assert.equal(context.document.getElementById("message").className, "message critical");
});

test("clicking the brand keeps the management token and refreshes without navigation", async () => {
  const { context, brand, location, requests } = createContext();
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));
  const before = requests.length;

  const event = brand.click();

  assert.equal(event.defaultPrevented, true, "brand must not perform its default / navigation");
  assert.equal(location.hash, "#t=one_time_token", "brand click must preserve the management token");
  await new Promise((resolve) => setImmediate(resolve));
  assert.ok(requests.length > before, "brand click should refresh status in place");
  assert.equal(requests.at(-1).options.headers.Authorization, "Bearer one_time_token");
});

test("tray preference messages update the checkbox and changes notify the shell", () => {
  const { context, hostMessages, emitHost } = createContext();
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  const checkbox = context.document.getElementById("minimize-tray");

  emitHost({ type: "trayPreference", value: true });
  assert.equal(checkbox.checked, true);
  checkbox.checked = false;
  for (const listener of checkbox.listeners.get("click") || []) listener();
  for (const listener of checkbox.listeners.get("change")) listener();
  assert.deepEqual(hostMessages, [{ type: "setTrayPreference", value: false }]);

  emitHost({ type: "trayPreferenceError", value: true });
  assert.equal(checkbox.checked, true);
  assert.match(context.document.getElementById("message").textContent, /无法保存托盘设置/);
});

test("autostart checkbox mirrors the Windows task and toggles it", async () => {
  const status = {
    phase: "disabled",
    busy: false,
    mode: "local",
    service: { name: "ChromeTranslateRepair", state: "not_installed" },
    autostart: { enabled: true, supported: true },
    capabilities: { toggle: true, recover: true, autostart: true, install: true, start: false, stop: false, restart: false, uninstall: false },
  };
  const { context, requests } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));

  const checkbox = context.document.getElementById("autostart");
  assert.equal(checkbox.checked, true);
  assert.equal(checkbox.disabled, false);

  checkbox.checked = false;
  for (const listener of checkbox.listeners.get("change")) listener();
  await new Promise((resolve) => setImmediate(resolve));
  await new Promise((resolve) => setImmediate(resolve));
  assert.ok(requests.some((request) => request.url === "/api/autostart/disable" && request.options.method === "POST"));
});

test("autostart is disabled when the Windows task integration is unavailable", async () => {
  const status = {
    phase: "disabled",
    busy: false,
    mode: "local",
    service: { name: "ChromeTranslateRepair", state: "not_installed" },
    autostart: { enabled: false, supported: false, error: "无法管理开机自启" },
    capabilities: { toggle: true, recover: true, autostart: false, install: true, start: false, stop: false, restart: false, uninstall: false },
  };
  const { context } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(context.document.getElementById("autostart").disabled, true);
  assert.match(context.document.getElementById("message").textContent, /无法管理开机自启/);
});

test("explicit Exit notifies the shell even when tray minimization is enabled", async () => {
  const { context, hostMessages } = createContext();
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  context.document.getElementById("minimize-tray").checked = true;
  context.document.getElementById("quit").click();
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(hostMessages, [{ type: "exit" }]);
});

test("cancelled Exit sends no host message", async () => {
  const { context, hostMessages } = createContext("#t=one_time_token", false);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  context.document.getElementById("quit").click();
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(hostMessages, []);
});

test("service mode renders service state and contextual actions", async () => {
  const status = {
    phase: "external",
    mode: "service",
    busy: false,
    service: { name: "ChromeTranslateRepair", state: "running" },
    capabilities: { toggle: false, recover: false, install: false, start: false, stop: true, restart: true, uninstall: false },
  };
  const { context, requests } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(context.document.getElementById("mode-label").textContent, "Windows 服务模式");
  assert.equal(context.document.getElementById("service-state").textContent, "运行中");
  assert.equal(context.document.getElementById("toggle").disabled, true);
  assert.equal(context.document.getElementById("service-stop").disabled, false);
  assert.equal(context.document.getElementById("service-start").disabled, true);
  context.document.getElementById("service-stop").click();
  await new Promise((resolve) => setImmediate(resolve));
  assert.ok(requests.some((request) => request.url === "/api/service/stop" && request.options.method === "POST"));
});

test("HTML removes Chrome-setting detection and exposes tray preference", () => {
  assert.doesNotMatch(htmlSource, /chrome-state|chrome-note|chrome:\/\/settings\/languages/);
  assert.match(htmlSource, /id="minimize-tray"/);
  assert.match(htmlSource, /id="autostart"/);
  assert.match(htmlSource, /退出或关机时自动还原/);
  assert.match(htmlSource, /id="service-install"/);
  assert.match(htmlSource, /高级：使用 Windows 服务/);
});
