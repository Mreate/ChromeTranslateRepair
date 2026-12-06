"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const appSource = fs.readFileSync(path.resolve(__dirname, "../app.js"), "utf8");
const htmlSource = fs.readFileSync(path.resolve(__dirname, "../index.html"), "utf8");
const stylesSource = fs.readFileSync(path.resolve(__dirname, "../styles.css"), "utf8");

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
    "status-description", "address", "address-note", "mode-label", "mode-note",
    "minimize-tray-setting", "minimize-tray-title", "minimize-tray-note", "autostart-setting", "preferences-card",
    "progress", "message", "logs",
  ];
  const elements = new Map(ids.map((id) => [id, new FakeElement(id)]));
  const diagnostics = new FakeElement();
  const brand = new FakeElement();
  brand.href = "/";
  const location = { hash };
  const requests = [];
  const hostMessages = [];
  const confirmMessages = [];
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
    confirm(message) { confirmMessages.push(message); return confirmResult; },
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
            autostart: { enabled: false, supported: true },
            capabilities: { toggle: true, recover: true, autostart: true },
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
    confirmMessages,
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
  assert.equal(context.document.getElementById("recover").hidden, false, "local mode keeps the residual cleanup button");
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

test("autostart checkbox mirrors the service start type and toggles it", async () => {
  const status = {
    phase: "disabled",
    busy: false,
    mode: "service",
    autostart: { enabled: true, supported: true },
    capabilities: { toggle: true, recover: false, autostart: true },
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

test("autostart is disabled when the service integration is unavailable", async () => {
  const status = {
    phase: "disabled",
    busy: false,
    mode: "local",
    autostart: { enabled: false, supported: false, error: "无法管理开机自启" },
    capabilities: { toggle: true, recover: true, autostart: false },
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

test("installed exit confirmation omits the translation reminder when translation is off", async () => {
  const status = {
    phase: "disabled",
    mode: "service",
    busy: false,
    autostart: { enabled: false, supported: true },
    capabilities: { toggle: true, recover: false, autostart: true },
  };
  const { context, confirmMessages } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));

  context.document.getElementById("quit").click();
  await new Promise((resolve) => setImmediate(resolve));

  assert.equal(confirmMessages.length, 1);
  assert.equal(confirmMessages[0], "确定退出吗？");
});

test("installed exit confirmation keeps the translation reminder when translation is on", async () => {
  const status = {
    phase: "enabled",
    mode: "service",
    busy: false,
    autostart: { enabled: false, supported: true },
    capabilities: { toggle: true, recover: false, autostart: true },
  };
  const { context, confirmMessages } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));

  context.document.getElementById("quit").click();
  await new Promise((resolve) => setImmediate(resolve));

  assert.equal(confirmMessages.length, 1);
  assert.match(confirmMessages[0], /如需关闭翻译/);
});

test("hidden elements stay hidden despite component display rules", () => {
  assert.match(stylesSource, /\[hidden\]\s*\{\s*display:\s*none\s*!important;?\s*\}/);
});

test("service mode keeps the translation toggle and controls the service through it", async () => {
  const status = {
    phase: "enabled",
    mode: "service",
    busy: false,
    address: "198.18.0.233:443",
    ip: "198.18.0.233",
    autostart: { enabled: false, supported: true },
    capabilities: { toggle: true, recover: false, autostart: true },
  };
  const { context, requests } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(context.document.getElementById("mode-label").textContent, "Windows 服务模式");
  assert.equal(context.document.getElementById("preferences-card").hidden, false);
  assert.equal(context.document.getElementById("minimize-tray-setting").hidden, false);
  assert.equal(context.document.getElementById("autostart-setting").hidden, false);
  assert.equal(context.document.getElementById("toggle").disabled, false);
  assert.equal(context.document.getElementById("toggle").textContent, "关闭翻译");
  assert.equal(context.document.getElementById("recover").disabled, true);
  assert.equal(context.document.getElementById("recover").hidden, true);
  context.document.getElementById("toggle").click();
  await new Promise((resolve) => setImmediate(resolve));
  assert.ok(requests.some((request) => request.url === "/api/disable" && request.options.method === "POST"));
});

test("service mode shows a stopped service as translation off", async () => {
  const status = {
    phase: "disabled",
    mode: "service",
    busy: false,
    autostart: { enabled: true, supported: true },
    capabilities: { toggle: true, recover: false, autostart: true },
  };
  const { context, requests } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));
  assert.equal(context.document.getElementById("address").textContent, "由服务管理");
  assert.equal(context.document.getElementById("toggle").textContent, "开启翻译");
  context.document.getElementById("toggle").click();
  await new Promise((resolve) => setImmediate(resolve));
  assert.ok(requests.some((request) => request.url === "/api/enable" && request.options.method === "POST"));
});

test("portable mode hides both tray and autostart preferences", async () => {
  const status = {
    phase: "disabled",
    mode: "local",
    portable: true,
    busy: false,
    autostart: { enabled: false, supported: false },
    capabilities: { toggle: true, recover: true, autostart: false },
  };
  const { context } = createContext("#t=one_time_token", true, status);
  vm.runInContext(appSource, context, { filename: "ui/app.js" });
  await new Promise((resolve) => setImmediate(resolve));

  assert.equal(context.document.getElementById("mode-label").textContent, "便携模式");
  assert.equal(context.document.getElementById("preferences-card").hidden, true);
  assert.equal(context.document.getElementById("minimize-tray-setting").hidden, true);
  assert.equal(context.document.getElementById("autostart-setting").hidden, true);
  assert.equal(context.document.getElementById("recover").hidden, false);
});

test("HTML removes Chrome-setting detection, service management and exposes tray preference", () => {
  assert.doesNotMatch(htmlSource, /chrome-state|chrome-note|chrome:\/\/settings\/languages/);
  assert.doesNotMatch(htmlSource, /service-install|service-start|service-stop|service-restart|service-uninstall|高级：使用 Windows 服务/);
  assert.match(htmlSource, /id="minimize-tray"/);
  assert.match(htmlSource, /id="minimize-tray-setting"/);
  assert.match(htmlSource, /id="preferences-card"/);
  assert.match(htmlSource, /id="autostart"/);
  assert.match(htmlSource, /id="autostart-setting"/);
  assert.match(htmlSource, /开机时由 Windows 服务自动开启翻译/);
  assert.match(htmlSource, /关闭翻译时自动还原/);
});
