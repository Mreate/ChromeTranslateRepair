"use strict";

class FakeNode {
  constructor(nodeType, ownerDocument) {
    this.nodeType = nodeType;
    this.ownerDocument = ownerDocument || null;
    this.parentNode = null;
    this.childNodes = [];
  }

  get firstChild() {
    return this.childNodes[0] || null;
  }

  get lastChild() {
    return this.childNodes[this.childNodes.length - 1] || null;
  }

  get nextSibling() {
    if (!this.parentNode) return null;
    const index = this.parentNode.childNodes.indexOf(this);
    return this.parentNode.childNodes[index + 1] || null;
  }

  get textContent() {
    if (this.nodeType === 3) return this.nodeValue;
    return this.childNodes.map((child) => child.textContent).join("");
  }

  set textContent(value) {
    const text = String(value);
    if (this.nodeType === 3) {
      this.nodeValue = text;
      return;
    }
    this.replaceChildren();
    if (text) this.appendChild(this.ownerDocument.createTextNode(text));
  }

  get innerHTML() {
    throw new Error("innerHTML must not be read by translation assets");
  }

  set innerHTML(value) {
    throw new Error(`innerHTML must not be written by translation assets: ${value}`);
  }

  appendChild(child) {
    if (child.parentNode) child.parentNode.removeChild(child);
    child.parentNode = this;
    child.ownerDocument = this.nodeType === 9 ? this : this.ownerDocument;
    this.childNodes.push(child);
    this._recordMutation({ type: "childList", target: this, addedNodes: [child], removedNodes: [] });
    return child;
  }

  removeChild(child) {
    const index = this.childNodes.indexOf(child);
    if (index < 0) throw new Error("Node is not a child");
    this.childNodes.splice(index, 1);
    child.parentNode = null;
    this._recordMutation({ type: "childList", target: this, addedNodes: [], removedNodes: [child] });
    return child;
  }

  replaceChildren() {
    const removed = this.childNodes;
    for (const child of removed) child.parentNode = null;
    this.childNodes = [];
    this._recordMutation({ type: "childList", target: this, addedNodes: [], removedNodes: removed });
  }

  _recordMutation(record) {
    if (this.ownerDocument && this.ownerDocument.nodeType === 9) {
      this.ownerDocument._recordMutation(record);
    }
  }

  contains(node) {
    for (let current = node; current; current = current.parentNode) {
      if (current === this) return true;
    }
    return false;
  }
}

class FakeText extends FakeNode {
  constructor(value, ownerDocument) {
    super(3, ownerDocument);
    this._nodeValue = String(value);
  }

  get nodeValue() {
    return this._nodeValue;
  }

  set nodeValue(value) {
    this._nodeValue = String(value);
    this._recordMutation({ type: "characterData", target: this });
  }

  get textContent() {
    return this.nodeValue;
  }

  set textContent(value) {
    this.nodeValue = String(value);
  }
}

class FakeElement extends FakeNode {
  constructor(tagName, ownerDocument) {
    super(1, ownerDocument);
    this.tagName = tagName.toUpperCase();
    this.localName = tagName.toLowerCase();
    this.attributes = new Map();
    this.style = {
      display: "",
      visibility: "",
      opacity: "",
      getPropertyValue(name) {
        return this[name] || "";
      },
    };
  }

  get className() {
    return this.getAttribute("class") || "";
  }

  set className(value) {
    this.setAttribute("class", value);
  }

  get lang() {
    return this.getAttribute("lang") || "";
  }

  get hidden() {
    return this.hasAttribute("hidden");
  }

  get isContentEditable() {
    for (let current = this; current && current.nodeType === 1; current = current.parentNode) {
      const value = (current.getAttribute("contenteditable") || "").toLowerCase();
      if (value === "true" || value === "" && current.hasAttribute("contenteditable")) return true;
      if (value === "false") return false;
    }
    return false;
  }

  getAttribute(name) {
    const key = name.toLowerCase();
    return this.attributes.has(key) ? this.attributes.get(key) : null;
  }

  setAttribute(name, value) {
    this.attributes.set(name.toLowerCase(), String(value));
  }

  hasAttribute(name) {
    return this.attributes.has(name.toLowerCase());
  }

  removeAttribute(name) {
    this.attributes.delete(name.toLowerCase());
  }
}

class FakeDocument extends FakeNode {
  constructor() {
    super(9, null);
    this.ownerDocument = this;
    this.documentElement = new FakeElement("html", this);
    this.body = new FakeElement("body", this);
    this.appendChild(this.documentElement);
    this.documentElement.appendChild(this.body);
  }

  createTextNode(value) {
    return new FakeText(value, this);
  }

  createElement(tagName) {
    return new FakeElement(tagName, this);
  }

  _recordMutation(record) {
    for (const observer of FakeMutationObserver.observers) {
      observer._deliver(record);
    }
  }

  get defaultView() {
    return globalThis;
  }
}

class FakeTreeWalker {
  constructor(root, whatToShow, filter) {
    this.root = root;
    this.currentNode = root;
    this.filter = filter;
  }

  nextNode() {
    let node = this.currentNode;
    while (node) {
      if (node.firstChild) {
        node = node.firstChild;
      } else {
        while (node && node !== this.root && !node.nextSibling) {
          node = node.parentNode;
        }
        if (!node || node === this.root) {
          this.currentNode = null;
          return null;
        }
        node = node.nextSibling;
      }
      if (node !== this.root && (!this.filter || this.filter(node))) {
        this.currentNode = node;
        return node;
      }
    }
    this.currentNode = null;
    return null;
  }
}

class FakeMutationObserver {
  constructor(callback) {
    this.callback = callback;
    this.target = null;
    this.options = null;
    FakeMutationObserver.observers.add(this);
  }

  observe(target, options) {
    this.target = target;
    this.options = options;
  }

  disconnect() {
    this.target = null;
    this.options = null;
    FakeMutationObserver.observers.delete(this);
  }

  _deliver(record) {
    if (!this.target || !this.options) return;
    if (record.target !== this.target && !this.target.contains(record.target)) return;
    this.callback([record], this);
  }
}

FakeMutationObserver.observers = new Set();

function createDocument() {
  return new FakeDocument();
}

function appendText(parent, value, document) {
  const node = document.createTextNode(value);
  parent.appendChild(node);
  return node;
}

module.exports = {
  FakeDocument,
  FakeElement,
  FakeMutationObserver,
  FakeText,
  FakeTreeWalker,
  appendText,
  createDocument,
};
