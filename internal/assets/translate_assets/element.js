(function (root) {
  "use strict";

  var google = root.google || (root.google = {});
  var translate = google.translate || (google.translate = {});

  var constants = translate._const || (translate._const = {});
  constants.client = "te_lib";
  constants.cssUrl = "https://translate.googleapis.com/translate_static/css/translateelement.css";
  constants.javascriptUrl = "https://translate.googleapis.com/translate_static/js/element/main.js";

  var bridge = root.cr && root.cr.googleTranslate;
  if (!bridge) {
    return;
  }

  if (typeof bridge.onLoadCSS === "function") {
    bridge.onLoadCSS(constants.cssUrl);
  }
  if (typeof bridge.onLoadJavascript === "function") {
    bridge.onLoadJavascript(constants.javascriptUrl);
  }
})(globalThis);
