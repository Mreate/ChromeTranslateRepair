"use strict";

const assert = require("node:assert/strict");
const fs = require("node:fs");
const path = require("node:path");
const test = require("node:test");
const vm = require("node:vm");

const { FakeMutationObserver, appendText, createDocument } = require("./fake-dom.js");

const mainSource = fs.readFileSync(path.resolve(__dirname, "../js/element/main.js"), "utf8");

function loadService(document, fetchImpl, extraGlobals) {
  const context = vm.createContext({
    console,
    document,
    fetch: fetchImpl,
    setTimeout,
    clearTimeout,
    AbortController,
    URLSearchParams,
    MutationObserver: globalThis.MutationObserver,
    ...extraGlobals,
  });
  vm.runInContext(mainSource, context, { filename: "main.js" });
  return context.google.translate.TranslateService;
}

function translate(service, source, target, root, options) {
  return new Promise((resolve, reject) => {
    service.translatePage(source, target, (error, result) => {
      if (error) reject(error);
      else resolve(result);
    }, root, options);
  });
}

async function waitFor(predicate) {
  for (let attempt = 0; attempt < 100; attempt += 1) {
    if (predicate()) return;
    await new Promise((resolve) => setTimeout(resolve, 5));
  }
  throw new Error("Condition was not reached");
}

test("translatePage batches visible text as plain form fields and never injects nodes", async () => {
  const document = createDocument();
  const nodes = [];
  for (let index = 0; index < 51; index += 1) {
    nodes.push(appendText(document.body, `text-${index}`, document));
  }
  appendText(document.body, " \n\t ", document);
  const originalChildCount = document.body.childNodes.length;

  const requests = [];
  const Service = loadService(document, async (url, options) => {
    requests.push({ url, options });
    const form = new URLSearchParams(options.body);
    return {
      ok: true,
      status: 200,
      async json() {
        return form.getAll("q").map((text) => `translated:${text}`);
      },
    };
  });
  const service = new Service();
  const result = await translate(service, "en", "zh-CN", document.body);

  assert.equal(requests.length, 2);
  assert.deepEqual(requests.map((request) => new URLSearchParams(request.options.body).getAll("q").length), [50, 1]);
  for (const request of requests) {
    assert.equal(request.url, "https://translate.googleapis.com/translate_a/t");
    assert.equal(request.options.method, "POST");
    assert.match(request.options.headers["Content-Type"], /^application\/x-www-form-urlencoded/);
    const form = new URLSearchParams(request.options.body);
    assert.equal(form.get("sl"), "en");
    assert.equal(form.get("tl"), "zh-CN");
    assert.equal(form.has("format"), false);
    assert.equal(form.has("dom"), false);
    assert.equal(form.has("ctt"), false);
  }

  for (let index = 0; index < nodes.length; index += 1) {
    assert.equal(nodes[index].nodeValue, `translated:text-${index}`);
  }
  assert.equal(document.body.childNodes[51].nodeValue, " \n\t ");
  assert.equal(document.body.childNodes.length, originalChildCount);
  assert.equal(document.body.childNodes[0], nodes[0]);
  assert.equal(result.translated, 51);
  assert.equal(result.source, "en");
  assert.equal(result.target, "zh-CN");
  assert.equal(service.isTranslating(), false);
});

test("translation skips excluded, opted-out, hidden, and editable content", async () => {
  const document = createDocument();
  const excludedTags = ["script", "style", "noscript", "template", "textarea", "input", "select", "option", "svg"];
  const excludedNodes = [];
  for (const tag of excludedTags) {
    const element = document.createElement(tag);
    document.body.appendChild(element);
    excludedNodes.push(appendText(element, `${tag} text`, document));
  }

  const optOutAttributes = ["notranslate", "translate", "skiptranslate"];
  for (const attribute of optOutAttributes) {
    const wrapper = document.createElement("span");
    wrapper.setAttribute(attribute, attribute === "translate" ? "no" : "");
    document.body.appendChild(wrapper);
    const inner = document.createElement("span");
    wrapper.appendChild(inner);
    excludedNodes.push(appendText(inner, `${attribute} text`, document));
  }

  const classOptOut = document.createElement("span");
  classOptOut.className = "other notranslate";
  document.body.appendChild(classOptOut);
  excludedNodes.push(appendText(classOptOut, "class opt-out", document));

  const classSkip = document.createElement("span");
  classSkip.className = "skiptranslate";
  document.body.appendChild(classSkip);
  excludedNodes.push(appendText(classSkip, "class skip", document));

  const ariaHidden = document.createElement("span");
  ariaHidden.setAttribute("aria-hidden", "true");
  document.body.appendChild(ariaHidden);
  excludedNodes.push(appendText(ariaHidden, "aria hidden", document));

  const hiddenAttribute = document.createElement("span");
  hiddenAttribute.setAttribute("hidden", "");
  document.body.appendChild(hiddenAttribute);
  excludedNodes.push(appendText(hiddenAttribute, "hidden attribute", document));

  const displayNone = document.createElement("span");
  displayNone.style.display = "none";
  document.body.appendChild(displayNone);
  excludedNodes.push(appendText(displayNone, "display none", document));

  const visibilityHidden = document.createElement("span");
  visibilityHidden.style.visibility = "hidden";
  document.body.appendChild(visibilityHidden);
  excludedNodes.push(appendText(visibilityHidden, "visibility hidden", document));

  const editable = document.createElement("div");
  editable.setAttribute("contenteditable", "");
  document.body.appendChild(editable);
  const editableChild = document.createElement("span");
  editable.appendChild(editableChild);
  excludedNodes.push(appendText(editableChild, "editable text", document));

  const visible = appendText(document.body, "Visible text", document);
  const submitted = [];
  const Service = loadService(
    document,
    async (url, options) => {
      const form = new URLSearchParams(options.body);
      submitted.push(...form.getAll("q"));
      return {
        ok: true,
        status: 200,
        async json() {
          return form.getAll("q").map((text) => `translated:${text}`);
        },
      };
    },
    {
      getComputedStyle(element) {
        return element.style;
      },
    }
  );

  await translate(new Service(), "auto", "fr", document.body);

  assert.deepEqual(submitted, ["Visible text"]);
  assert.equal(visible.nodeValue, "translated:Visible text");
  for (const node of excludedNodes) {
    assert.equal(node.nodeValue.includes("translated:"), false);
  }
});

test("restore is exact, root-scoped, and idempotent", async () => {
  const document = createDocument();
  const scope = document.createElement("section");
  document.body.appendChild(scope);
  const spaced = appendText(scope, "  Alpha\n", document);
  const plain = appendText(scope, "Beta", document);
  const outside = appendText(document.body, "Outside", document);

  const Service = loadService(document, async (url, options) => {
    const form = new URLSearchParams(options.body);
    return {
      ok: true,
      status: 200,
      async json() {
        return form.getAll("q").map((text) => `fr:${text}`);
      },
    };
  });
  const service = new Service();
  await translate(service, "en", "fr", scope);

  assert.equal(spaced.nodeValue, "fr:  Alpha\n");
  assert.equal(plain.nodeValue, "fr:Beta");
  assert.equal(outside.nodeValue, "Outside");
  assert.equal(await service.restore(), 2);
  assert.equal(spaced.nodeValue, "  Alpha\n");
  assert.equal(plain.nodeValue, "Beta");
  assert.equal(await service.restore(), 0);
  assert.equal(spaced.nodeValue, "  Alpha\n");
  assert.equal(plain.nodeValue, "Beta");
});

test("restore aborts an in-flight request and a late response cannot write", async () => {
  const document = createDocument();
  const node = appendText(document.body, "Original", document);
  let resolveRequest;
  let requestSignal;
  const Service = loadService(document, (url, options) => {
    requestSignal = options.signal;
    return new Promise((resolve) => {
      resolveRequest = resolve;
    });
  });
  const service = new Service();
  const operation = translate(service, "en", "fr", document.body);
  const rejection = assert.rejects(operation, (error) => error.code === "ABORT_ERR");

  assert.equal(service.isTranslating(), true);
  assert.equal(requestSignal.aborted, false);
  await service.restore();
  assert.equal(requestSignal.aborted, true);
  assert.equal(service.isTranslating(), false);
  assert.equal(node.nodeValue, "Original");

  resolveRequest({
    ok: true,
    status: 200,
    async json() {
      return ["Late translation"];
    },
  });
  await rejection;
  await new Promise((resolve) => setTimeout(resolve, 10));
  assert.equal(node.nodeValue, "Original");
});

test("a newer translation generation supersedes an older response", async () => {
  const document = createDocument();
  const node = appendText(document.body, "Original", document);
  let resolveFirst;
  const Service = loadService(document, async (url, options) => {
    const form = new URLSearchParams(options.body);
    if (form.get("tl") === "fr") {
      return new Promise((resolve) => {
        resolveFirst = resolve;
      });
    }
    return {
      ok: true,
      status: 200,
      async json() {
        return ["New translation"];
      },
    };
  });
  const service = new Service();
  const first = translate(service, "en", "fr", document.body);
  const firstRejection = assert.rejects(first, (error) => error.code === "ABORT_ERR");
  const second = translate(service, "en", "de", document.body);
  await second;
  assert.equal(node.nodeValue, "New translation");

  resolveFirst({
    ok: true,
    status: 200,
    async json() {
      return ["Old translation"];
    },
  });
  await firstRejection;
  assert.equal(node.nodeValue, "New translation");
});

test("progress reports completed text after every batch", async () => {
  const document = createDocument();
  appendText(document.body, "One", document);
  appendText(document.body, "Two", document);
  appendText(document.body, "Three", document);
  const progress = [];
  const Service = loadService(document, async (url, options) => {
    const form = new URLSearchParams(options.body);
    return {
      ok: true,
      status: 200,
      async json() {
        return form.getAll("q").map((text) => `translated:${text}`);
      },
    };
  });

  await translate(new Service(), "en", "fr", document.body, {
    batchSize: 1,
    progress(event) {
      progress.push(event);
    },
  });

  assert.deepEqual(progress.map((event) => event.completed), [1, 2, 3]);
  assert.deepEqual(progress.map((event) => event.total), [3, 3, 3]);
  assert.equal(progress[2].state, "complete");
});

test("MutationObserver translates added text once without observing its own writes", async () => {
  const document = createDocument();
  const existing = appendText(document.body, "Existing", document);
  const requests = [];
  const Service = loadService(
    document,
    async (url, options) => {
      const form = new URLSearchParams(options.body);
      const texts = form.getAll("q");
      requests.push(texts);
      return {
        ok: true,
        status: 200,
        async json() {
          return texts.map((text) => `translated:${text}`);
        },
      };
    },
    {
      MutationObserver: FakeMutationObserver,
      getComputedStyle(element) {
        return element.style;
      },
    }
  );
  const service = new Service();
  await translate(service, "en", "fr", document.body);
  assert.equal(existing.nodeValue, "translated:Existing");
  assert.equal(requests.length, 1);

  const addedElement = document.createElement("p");
  const addedText = appendText(addedElement, "Added", document);
  document.body.appendChild(addedElement);
  await waitFor(() => requests.length === 2 && addedText.nodeValue === "translated:Added");
  await new Promise((resolve) => setTimeout(resolve, 20));

  assert.equal(requests.length, 2);
  assert.deepEqual(requests[1], ["Added"]);
  assert.equal(addedElement.childNodes.length, 1);
  assert.equal(document.body.childNodes.length, 2);
});

test("mutations during a pending initial batch do not double-translate later nodes", async () => {
  const document = createDocument();
  const first = appendText(document.body, "One", document);
  const second = appendText(document.body, "Two", document);
  const requests = [];
  let releaseFirst;
  const Service = loadService(
    document,
    async (url, options) => {
      const texts = new URLSearchParams(options.body).getAll("q");
      requests.push(texts);
      if (texts[0] === "One") {
        return new Promise((resolve) => { releaseFirst = resolve; });
      }
      return {
        ok: true,
        status: 200,
        async json() {
          return texts.map((text) => `translated:${text}`);
        },
      };
    },
    {
      MutationObserver: FakeMutationObserver,
      getComputedStyle(element) { return element.style; },
    }
  );
  const service = new Service();
  const initial = translate(service, "en", "fr", document.body, { batchSize: 1 });
  await waitFor(() => requests.length === 1 && releaseFirst);

  const addedElement = document.createElement("p");
  const added = appendText(addedElement, "Added", document);
  document.body.appendChild(addedElement);
  await waitFor(() => added.nodeValue === "translated:Added");
  releaseFirst({ ok: true, status: 200, async json() { return ["translated:One"]; } });
  await initial;
  await new Promise((resolve) => setTimeout(resolve, 20));

  assert.deepEqual(requests.flat().sort(), ["Added", "One", "Two"]);
  assert.deepEqual([first.nodeValue, second.nodeValue, added.nodeValue], [
    "translated:One",
    "translated:Two",
    "translated:Added",
  ]);
});

test("static translation defaults to the document body and treats markup-like output as literal text", async () => {
  const document = createDocument();
  const original = "Hello <b>world</b>";
  const node = appendText(document.body, original, document);
  const Service = loadService(document, async (url, options) => {
    const text = new URLSearchParams(options.body).get("q");
    return {
      ok: true,
      status: 200,
      async json() {
        return [["<img src=x onerror=alert(1)>", text]];
      },
    };
  });

  await new Promise((resolve, reject) => {
    Service.translatePage("en", "fr", (error, result) => {
      if (error) reject(error);
      else resolve(result);
    });
  });

  assert.equal(node.nodeValue, "<img src=x onerror=alert(1)>");
  assert.equal(node.nodeType, 3);
  assert.equal(document.body.childNodes.length, 1);
  assert.equal(document.body.childNodes[0], node);
  await Service.restore();
  assert.equal(node.nodeValue, original);
});

test("a failed later batch restores every text node written by earlier batches", async () => {
  const document = createDocument();
  const nodes = ["One", "Two", "Three"].map((text) => appendText(document.body, text, document));
  let requestCount = 0;
  const Service = loadService(document, async (url, options) => {
    requestCount += 1;
    if (requestCount === 2) {
      return { ok: false, status: 502 };
    }
    const form = new URLSearchParams(options.body);
    return {
      ok: true,
      status: 200,
      async json() {
        return form.getAll("q").map((text) => `translated:${text}`);
      },
    };
  });
  const service = new Service();

  await assert.rejects(
    translate(service, "en", "fr", document.body, { batchSize: 1 }),
    (error) => error.code === "TRANSLATION_REQUEST_FAILED"
  );

  assert.deepEqual(nodes.map((node) => node.nodeValue), ["One", "Two", "Three"]);
  assert.equal(service.isTranslating(), false);
  assert.equal(await service.restore(), 0);
});

test("a non-editable island inside an editable container remains translatable", async () => {
  const document = createDocument();
  const editable = document.createElement("div");
  editable.setAttribute("contenteditable", "true");
  document.body.appendChild(editable);
  const editableText = appendText(editable, "Editable", document);
  const readOnly = document.createElement("span");
  readOnly.setAttribute("contenteditable", "false");
  editable.appendChild(readOnly);
  const readOnlyText = appendText(readOnly, "Read only", document);
  const submitted = [];
  const Service = loadService(
    document,
    async (url, options) => {
      const form = new URLSearchParams(options.body);
      submitted.push(...form.getAll("q"));
      return {
        ok: true,
        status: 200,
        async json() {
          return form.getAll("q").map((text) => `translated:${text}`);
        },
      };
    },
    {
      getComputedStyle(element) {
        return element.style;
      },
    }
  );

  await translate(new Service(), "en", "fr", document.body);
  assert.deepEqual(submitted, ["Read only"]);
  assert.equal(editableText.nodeValue, "Editable");
  assert.equal(readOnlyText.nodeValue, "translated:Read only");
});

test("an explicit root still honors translation opt-outs on its ancestors", async () => {
  const document = createDocument();
  document.documentElement.setAttribute("translate", "no");
  const scope = document.createElement("section");
  document.body.appendChild(scope);
  const node = appendText(scope, "Skipped", document);
  let requests = 0;
  const Service = loadService(document, async () => {
    requests += 1;
    throw new Error("No request should be made");
  });

  const result = await translate(new Service(), "en", "fr", scope);
  assert.equal(requests, 0);
  assert.equal(result.total, 0);
  assert.equal(node.nodeValue, "Skipped");
});

test("setCheckVisibility(false) permits translation of otherwise hidden text", async () => {
  const document = createDocument();
  const element = document.createElement("span");
  element.style.display = "none";
  document.body.appendChild(element);
  const node = appendText(element, "Hidden", document);
  const Service = loadService(
    document,
    async (url, options) => {
      const form = new URLSearchParams(options.body);
      return {
        ok: true,
        status: 200,
        async json() {
          return form.getAll("q").map((text) => `translated:${text}`);
        },
      };
    },
    {
      getComputedStyle(target) {
        return target.style;
      },
    }
  );
  const service = new Service();
  service.setCheckVisibility(false);

  await translate(service, "en", "fr", document.body);
  assert.equal(node.nodeValue, "translated:Hidden");
});


test("translatePage uses Chromium native three-argument callback", async () => {
  const document = createDocument();
  appendText(document.body, "Hello", document);
  const Service = loadService(document, async (url, options) => {
    const form = new URLSearchParams(options.body);
    return { ok: true, status: 200, async json() { return form.getAll("q").map((text) => `译:${text}`); } };
  });
  const calls = [];
  await new Service().translatePage("en", "zh-CN", (progress, finished, errorCode) => {
    calls.push([progress, finished, errorCode]);
  });
  assert.deepEqual(calls, [[1, true, 0]]);
});


test("a failed mutation operation invalidates sibling late responses", async () => {
  const document = createDocument();
  appendText(document.body, "Seed", document);
  const pending = new Map();
  const Service = loadService(document, async (url, options) => {
    const text = new URLSearchParams(options.body).get("q");
    if (text === "Seed") {
      return { ok: true, status: 200, async json() { return ["Seed translated"]; } };
    }
    return new Promise((resolve) => pending.set(text, resolve));
  }, { MutationObserver: FakeMutationObserver, getComputedStyle(element) { return element.style; } });
  const service = new Service();
  await translate(service, "en", "fr", document.body, { batchSize: 1 });

  const firstElement = document.createElement("p");
  const firstNode = appendText(firstElement, "First", document);
  document.body.appendChild(firstElement);
  await waitFor(() => pending.has("First"));
  const secondElement = document.createElement("p");
  const secondNode = appendText(secondElement, "Second", document);
  document.body.appendChild(secondElement);
  await waitFor(() => pending.has("Second"));

  pending.get("First")({ ok: false, status: 502 });
  await waitFor(() => firstNode.nodeValue === "First" && !service.isTranslating());
  pending.get("Second")({ ok: true, status: 200, async json() { return ["Second translated"]; } });
  await new Promise((resolve) => setTimeout(resolve, 20));
  assert.equal(firstNode.nodeValue, "First");
  assert.equal(secondNode.nodeValue, "Second");
});
