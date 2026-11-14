# Third-party notices

## Brave go-translate

The files under `assets/static/v1/` are copied from Brave's `go-translate` project:

- Source: https://github.com/brave/go-translate
- License: Mozilla Public License 2.0 (see `LICENSE-BRAVE`)
- The bundled `element.js` also contains Closure Library code marked Apache-2.0.

Modification: `element.js` has `_plla` (the supported-languages URL) pointed at
the local `translate.googleapis.com/translate_a/l` endpoint instead of
`translate-pa.googleapis.com/v1/supportedLanguages`.

The local server and Edge protocol adapter in this repository are new code. HTML
translation responses use Chromium's `[translated, source]` pair shape so the
bundled script can map `<a i=N>` placeholders back to inline elements;
plain-text responses use the flat string-array shape. The local language-list
endpoint also answers the script's sandboxed JSONP request.
