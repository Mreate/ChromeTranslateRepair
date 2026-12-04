(function (root) {
  "use strict";

  var google = root.google || (root.google = {});
  var translate = google.translate || (google.translate = {});

  function errorWithCode(message, code) {
    var error = new Error(message);
    if (code) {
      error.code = code;
    }
    return error;
  }

  function report(callback, error, result) {
    if (typeof callback !== "function") {
      return;
    }
    if (error) {
      callback(error);
    } else if (callback.length >= 2) {
      callback(null, result);
    } else if (callback.length === 1) {
      callback(result);
    } else {
      callback();
    }
  }

  function reportTranslate(callback, error, result) {
    if (typeof callback !== "function") {
      return;
    }
    if (callback.length >= 3) {
      // Chromium's native bridge uses (progress, finished, errorCode).
      callback(error ? 0 : 1, !error, error ? 1 : 0);
      return;
    }
    report(callback, error, result);
  }

  function rejectedPromise(error) {
    var promise = Promise.reject(error);
    promise.catch(function () {});
    return promise;
  }

  var excludedTags = {
    SCRIPT: true,
    STYLE: true,
    NOSCRIPT: true,
    TEMPLATE: true,
    TEXTAREA: true,
    INPUT: true,
    SELECT: true,
    OPTION: true,
    SVG: true,
  };

  function attribute(element, name) {
    return typeof element.getAttribute === "function" ? element.getAttribute(name) : null;
  }

  function hasAttribute(element, name) {
    return typeof element.hasAttribute === "function" ? element.hasAttribute(name) : attribute(element, name) !== null;
  }

  function hasTranslateOptOut(element) {
    if (hasAttribute(element, "notranslate") || hasAttribute(element, "skiptranslate")) {
      return true;
    }
    if (String(attribute(element, "translate") || "").trim().toLowerCase() === "no") {
      return true;
    }
    var className = String(attribute(element, "class") || "");
    return /(^|\s)(notranslate|skiptranslate)(\s|$)/i.test(className);
  }

  function isEditable(element) {
    if (element.isContentEditable) {
      return true;
    }
    for (var current = element; current && current.nodeType === 1; current = current.parentNode) {
      if (!hasAttribute(current, "contenteditable")) {
        continue;
      }
      var value = String(attribute(current, "contenteditable") || "").trim().toLowerCase();
      if (value === "false") {
        return false;
      }
      return true;
    }
    return false;
  }

  function isHidden(element) {
    if (
      hasAttribute(element, "hidden") ||
      String(attribute(element, "aria-hidden") || "").trim().toLowerCase() === "true"
    ) {
      return true;
    }
    var style = typeof root.getComputedStyle === "function" ? root.getComputedStyle(element) : element.style;
    if (!style) {
      return false;
    }
    function read(name) {
      return String(
        typeof style.getPropertyValue === "function" ? style.getPropertyValue(name) : style[name] || ""
      ).trim().toLowerCase();
    }
    return (
      read("display") === "none" ||
      read("visibility") === "hidden" ||
      read("visibility") === "collapse" ||
      read("opacity") === "0" ||
      read("content-visibility") === "hidden"
    );
  }

  function TranslateService() {
    if (!(this instanceof TranslateService)) {
      return new TranslateService();
    }

    this._clickThrough = false;
    this._checkVisibility = true;
    this._translating = false;
    this._languages = null;
    this._languageRequest = null;
    this._generation = 0;
    this._controller = null;
    this._records = new Map();
    this._root = null;
    this._options = null;
    this._source = null;
    this._target = null;
    this._translated = 0;
    this._total = 0;
    this._operationCount = 0;
    this._observer = null;
    this._mutationTimer = null;
    this._watching = false;
  }

  TranslateService.prototype.isAvailable = function () {
    return Boolean(root.document && typeof root.fetch === "function");
  };

  TranslateService.prototype.getPageLanguage = function (callback) {
    var document = root.document;
    if (!document || !document.documentElement) {
      var unavailable = errorWithCode("No document is available", "NO_DOCUMENT");
      report(callback, unavailable);
      return "auto";
    }

    var language = "";
    var html = document.documentElement;
    if (typeof html.getAttribute === "function") {
      language = html.getAttribute("lang") || "";
    }
    if (!language && html.lang) {
      language = html.lang;
    }
    if (!language && typeof document.querySelector === "function") {
      var meta = document.querySelector('meta[http-equiv="content-language" i]');
      if (meta) {
        language = meta.getAttribute("content") || "";
      }
    }
    if (!language && root.navigator && root.navigator.language) {
      language = root.navigator.language;
    }

    language = String(language || "auto").split(",")[0].trim() || "auto";
    report(callback, null, language);
    return language;
  };

  TranslateService.prototype.getSupportedLanguages = function (callback) {
    var self = this;

    if (this._languages) {
      report(callback, null, this._languages);
      return Promise.resolve(this._languages);
    }

    if (this._languageRequest) {
      this._languageRequest.then(
        function (languages) {
          report(callback, null, languages);
        },
        function (error) {
          report(callback, error);
        }
      );
      return this._languageRequest;
    }

    if (typeof root.fetch !== "function") {
      var unavailable = errorWithCode("Fetch is not available", "NO_FETCH");
      report(callback, unavailable);
      return rejectedPromise(unavailable);
    }

    this._languageRequest = Promise.resolve()
      .then(function () {
        return root.fetch("https://translate.googleapis.com/translate_a/l?client=te_lib", {
          method: "GET",
          headers: { Accept: "application/json" },
          credentials: "same-origin",
        });
      })
      .then(function (response) {
        if (!response || !response.ok) {
          throw errorWithCode("Language request failed", "LANGUAGE_REQUEST_FAILED");
        }
        return response.json();
      })
      .then(function (languages) {
        if (
          !languages ||
          typeof languages !== "object" ||
          !languages.sl ||
          typeof languages.sl !== "object" ||
          !languages.tl ||
          typeof languages.tl !== "object"
        ) {
          throw errorWithCode("Invalid language response", "INVALID_LANGUAGE_RESPONSE");
        }
        self._languages = languages;
        self._languageRequest = null;
        return languages;
      })
      .catch(function (error) {
        self._languageRequest = null;
        throw error;
      });

    this._languageRequest.then(
      function (languages) {
        report(callback, null, languages);
      },
      function (error) {
        report(callback, error);
      }
    );
    return this._languageRequest;
  };

  TranslateService.prototype.setClickThrough = function (enabled) {
    this._clickThrough = Boolean(enabled);
    return this._clickThrough;
  };

  TranslateService.prototype.setCheckVisibility = function (enabled) {
    this._checkVisibility = Boolean(enabled);
    return this._checkVisibility;
  };

  TranslateService.prototype.isTranslating = function () {
    return this._translating;
  };

  TranslateService.prototype._abortError = function () {
    return errorWithCode("Translation was cancelled", "ABORT_ERR");
  };

  TranslateService.prototype._assertGeneration = function (generation) {
    if (generation !== this._generation) {
      throw this._abortError();
    }
  };

  TranslateService.prototype._pruneRecords = function () {
    this._records.forEach(function (record, node) {
      if (!node.parentNode) {
        this._records.delete(node);
      }
    }, this);
  };

  TranslateService.prototype._restoreRecords = function () {
    var restored = 0;
    this._pruneRecords();

    this._records.forEach(function (record, node) {
      if (node.nodeValue !== record.original && node.nodeValue !== record.translated) {
        return;
      }
      if (node.nodeValue !== record.original) {
        node.nodeValue = record.original;
        restored += 1;
      }
    });
    this._records.clear();
    return restored;
  };

  TranslateService.prototype._stopObserver = function () {
    if (this._observer) {
      this._observer.disconnect();
      this._observer = null;
    }
    if (this._mutationTimer !== null) {
      root.clearTimeout(this._mutationTimer);
      this._mutationTimer = null;
    }
    this._watching = false;
  };

  TranslateService.prototype._startObserver = function (translationRoot, generation) {
    var self = this;
    if (typeof root.MutationObserver !== "function") {
      return;
    }
    this._watching = true;
    this._observer = new root.MutationObserver(function () {
      if (!self._watching || generation !== self._generation || self._mutationTimer !== null) {
        return;
      }
      self._mutationTimer = root.setTimeout(function () {
        self._scanMutations(generation);
      }, 0);
    });
    this._observer.observe(translationRoot, {
      subtree: true,
      childList: true,
      characterData: true,
    });
  };

  TranslateService.prototype._scanMutations = function (generation) {
    this._mutationTimer = null;
    if (!this._watching || generation !== this._generation || !this._root) {
      return;
    }

    this._pruneRecords();
    var nodes = this._collectTextNodes(this._root).filter(function (node) {
      return !this._records.has(node);
    }, this);
    if (!nodes.length) {
      return;
    }

    var self = this;
    this._total += nodes.length;
    this._operationCount += 1;
    this._translating = true;
    if (!this._controller && typeof root.AbortController === "function") {
      this._controller = new root.AbortController();
    }

    var operation = this._translateNodes(nodes, this._source, this._target, generation);
    operation.then(
      function () {
        self._finishOperation(generation, false);
      },
      function () {
        self._finishOperation(generation, true);
      }
    );
  };

  TranslateService.prototype._finishOperation = function (generation, failed) {
    if (generation !== this._generation) {
      return false;
    }
    if (failed) {
      // Invalidate every sibling request before restoring, otherwise a late
      // response from another batch can write after the rollback.
      this._cancelActive();
      return true;
    }
    this._operationCount = Math.max(0, this._operationCount - 1);
    this._translating = this._operationCount > 0;
    if (!this._translating) {
      this._controller = null;
    }
    return true;
  };

  TranslateService.prototype._emitProgress = function (state) {
    var options = this._options;
    if (!options || typeof options.progress !== "function") {
      return;
    }
    options.progress({
      source: this._source,
      target: this._target,
      completed: this._translated,
      total: this._total,
      state: state,
    });
  };

  TranslateService.prototype._cancelActive = function () {
    this._generation += 1;
    this._stopObserver();
    if (this._controller) {
      this._controller.abort();
      this._controller = null;
    }
    var restored = this._restoreRecords();
    this._translating = false;
    this._operationCount = 0;
    this._root = null;
    this._options = null;
    this._source = null;
    this._target = null;
    this._translated = 0;
    this._total = 0;
    return restored;
  };

  TranslateService.prototype._isEligibleText = function (node) {
    if (!node.nodeValue || !node.nodeValue.trim()) {
      return false;
    }
    if (node.parentNode && isEditable(node.parentNode)) {
      return false;
    }

    for (var current = node.parentNode; current; current = current.parentNode) {
      if (current.nodeType === 1) {
        var tagName = String(current.tagName || current.localName || "").toUpperCase();
        if (excludedTags[tagName] || hasTranslateOptOut(current)) {
          return false;
        }
        if (this._checkVisibility && isHidden(current)) {
          return false;
        }
      }
    }
    return true;
  };

  TranslateService.prototype._collectTextNodes = function (root) {
    var nodes = [];
    var stack = [];

    if (root.nodeType === 3) {
      if (this._isEligibleText(root)) {
        nodes.push(root);
      }
      return nodes;
    }

    for (var index = root.childNodes.length - 1; index >= 0; index -= 1) {
      stack.push(root.childNodes[index]);
    }

    while (stack.length) {
      var node = stack.pop();
      if (node.nodeType === 3) {
        if (this._isEligibleText(node)) {
          nodes.push(node);
        }
      } else if (node.nodeType === 1) {
        for (var childIndex = node.childNodes.length - 1; childIndex >= 0; childIndex -= 1) {
          stack.push(node.childNodes[childIndex]);
        }
      }
    }
    return nodes;
  };

  TranslateService.prototype._requestBatch = function (texts, source, target, signal) {
    var form = new root.URLSearchParams();
    texts.forEach(function (text) {
      form.append("q", text);
    });
    form.set("sl", source);
    form.set("tl", target);

    return Promise.resolve(
      root.fetch("https://translate.googleapis.com/translate_a/t", {
        method: "POST",
        headers: {
          "Content-Type": "application/x-www-form-urlencoded;charset=UTF-8",
          Accept: "application/json",
        },
        body: form.toString(),
        credentials: "same-origin",
        signal: signal,
      })
    )
      .then(function (response) {
        if (!response || !response.ok) {
          var status = response ? response.status : 0;
          throw errorWithCode("Translation request failed (HTTP " + status + ")", "TRANSLATION_REQUEST_FAILED");
        }
        return response.json();
      })
      .then(function (payload) {
        if (!Array.isArray(payload) || payload.length !== texts.length) {
          throw errorWithCode("Translation response length does not match the request", "INVALID_TRANSLATION_RESPONSE");
        }
        return payload.map(function (item) {
          var translated = Array.isArray(item) ? item[0] : item;
          if (typeof translated !== "string") {
            throw errorWithCode("Translation response contains a non-text value", "INVALID_TRANSLATION_RESPONSE");
          }
          return translated;
        });
      });
  };

  TranslateService.prototype._translateNodes = async function (nodes, source, target, generation) {
    var self = this;
    var options = this._options || {};
    var requestedSize = Number(options.batchSize) || 50;
    var batchSize = Math.max(1, Math.min(100, Math.floor(requestedSize)));
    var maxCharacters = Math.max(1, Number(options.maxBatchCharacters) || 12000);
    // Claim every node before the first await. Otherwise MutationObserver can
    // treat later nodes from this same pass as newly added while an earlier
    // batch is still pending, translating them twice.
    var originalByNode = new Map();
    nodes.forEach(function (node) {
      if (!this._records.has(node)) {
        this._records.set(node, { original: node.nodeValue, translated: node.nodeValue });
      }
      originalByNode.set(node, this._records.get(node).original);
    }, this);
    var batches = [];
    var batch = [];
    var characters = 0;

    nodes.forEach(function (node) {
      var length = node.nodeValue.length;
      if (batch.length && (batch.length >= batchSize || characters + length > maxCharacters)) {
        batches.push(batch);
        batch = [];
        characters = 0;
      }
      batch.push(node);
      characters += length;
    });
    if (batch.length) {
      batches.push(batch);
    }

    for (var batchIndex = 0; batchIndex < batches.length; batchIndex += 1) {
      var currentBatch = batches[batchIndex];
      var originals = currentBatch.map(function (node) {
        return originalByNode.get(node);
      });

      self._assertGeneration(generation);
      var translations = await this._requestBatch(
        originals,
        source,
        target,
        this._controller ? this._controller.signal : undefined
      );
      self._assertGeneration(generation);

      for (var index = 0; index < currentBatch.length; index += 1) {
        var node = currentBatch[index];
        if (node.nodeValue !== originals[index]) {
          continue;
        }
        node.nodeValue = translations[index];
        var record = this._records.get(node);
        record.translated = translations[index];
        this._translated += 1;
      }

      this._emitProgress(
        batchIndex === batches.length - 1 && this._translated >= this._total ? "complete" : "translating"
      );
    }

    return {
      source: source,
      target: target,
      translated: this._translated,
      total: nodes.length,
    };
  };

  TranslateService.prototype.translatePage = function (source, target, callback, translationRoot, options) {
    var self = this;
    var document = translationRoot && translationRoot.nodeType === 9 ? translationRoot : root.document;

    this._cancelActive();

    var translationTarget = translationRoot;
    if (!translationTarget) {
      translationTarget = document && (document.body || document.documentElement);
    }
    if (
      !translationTarget ||
      (translationTarget.nodeType !== 1 && translationTarget.nodeType !== 9 && translationTarget.nodeType !== 11 && translationTarget.nodeType !== 3)
    ) {
      var noRoot = errorWithCode("No translation root is available", "NO_ROOT");
      reportTranslate(callback, noRoot);
      return rejectedPromise(noRoot);
    }
    if (!target || target === "auto") {
      var invalidTarget = errorWithCode("A concrete target language is required", "INVALID_TARGET");
      reportTranslate(callback, invalidTarget);
      return rejectedPromise(invalidTarget);
    }
    if (typeof root.fetch !== "function") {
      var noFetch = errorWithCode("Fetch is not available", "NO_FETCH");
      reportTranslate(callback, noFetch);
      return rejectedPromise(noFetch);
    }

    source = String(source || "auto");
    target = String(target);
    var generation = (this._generation += 1);
    var nodes = this._collectTextNodes(translationTarget);

    this._root = translationTarget;
    this._options = options && typeof options === "object" ? options : {};
    this._source = source;
    this._target = target;
    this._translated = 0;
    this._total = nodes.length;
    this._operationCount = 1;
    this._translating = true;
    this._controller = typeof root.AbortController === "function" ? new root.AbortController() : null;
    this._startObserver(translationTarget, generation);

    var operation = this._translateNodes(nodes, source, target, generation);
    operation.then(
      function (result) {
        self._finishOperation(generation, false);
        reportTranslate(callback, null, result);
      },
      function (error) {
        self._finishOperation(generation, true);
        reportTranslate(callback, error);
      }
    );
    return operation;
  };

  TranslateService.prototype.restore = function () {
    return Promise.resolve(this._cancelActive());
  };

  var singleton;

  TranslateService.getInstance = function () {
    if (!singleton) {
      singleton = new TranslateService();
    }
    return singleton;
  };

  [
    "isAvailable",
    "getSupportedLanguages",
    "getPageLanguage",
    "setClickThrough",
    "translatePage",
    "restore",
    "isTranslating",
    "setCheckVisibility",
  ].forEach(function (method) {
    TranslateService[method] = function () {
      return TranslateService.getInstance()[method].apply(TranslateService.getInstance(), arguments);
    };
  });

  translate.TranslateService = TranslateService;

  // Chromium creates its internal translation library only after this
  // readiness callback. Fetching main.js alone is not enough: without it the
  // native translate entry point remains unavailable even though the script
  // loaded successfully.
  var bridge = root.cr && root.cr.googleTranslate;
  if (bridge && typeof bridge.onTranslateElementLoad === "function") {
    bridge.onTranslateElementLoad();
  }
})(globalThis);
