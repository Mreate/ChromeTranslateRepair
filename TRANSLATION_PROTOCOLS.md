# Chrome / Edge 翻译协议

本文说明本地 HTTPS 服务如何把 Chrome 原生翻译请求转换为 Microsoft Edge
`translatetext` 请求。主要代码位于 `cmd/ChromeTranslateRepair/server.go`，
浏览器客户端位于 `internal/assets/translate_assets/`。

## 1. 总览

| 项目 | Chrome 侧 | Edge 侧 |
|---|---|---|
| 翻译请求 | `POST /translate_a/t` 表单 | `POST /translate/translatetext` JSON |
| 语言列表 | `GET /translate_a/l`，支持 JSONP | 本地维护 |
| 文本参数 | 可重复的 `q` | JSON 字符串数组 |
| 源语言 | `sl=auto/en/...` | `from=`，空值表示自动检测 |
| 目标语言 | `tl=zh-CN/...` | `to=zh-Hans/...` |
| HTML | `format=html` / `ctt=1` / `dom=1` | `textType=html` |
| 响应 | 纯文本为扁平字符串数组 | 对象数组，取 `translations[0].text` |

## 2. 浏览器加载契约

Chromium 原生入口仍是：

```text
GET /translate_a/element.js?cb=cr.googleTranslate.onTranslateElementLoad&clc=cr.googleTranslate.onLoadCSS&jlc=cr.googleTranslate.onLoadJavascript
```

运行日志中还观察到生成式模块地址：

```text
GET /_/translate_http/_/js/k=translate_http.tr.zh_CN.<version>/d=1/ed=1/rs=<hash>/m=el_main
```

本地服务只匹配稳定的 `/_/translate_http/_/js/` 前缀和 `/m=el_main` 模块名，
版本与哈希段保持不透明，并为该兼容路径返回同一份自研 `element.js`。
原生入口和兼容路径最终都必须到达 `main.js` 的就绪握手。

本项目自研 `element.js` 依次调用：

```text
cr.googleTranslate.onLoadCSS(
  https://translate.googleapis.com/translate_static/css/translateelement.css)
cr.googleTranslate.onLoadJavascript(
  https://translate.googleapis.com/translate_static/js/element/main.js)
```

`main.js` 暴露 `google.translate.TranslateService`，兼容以下公共方法：

- `getInstance()`
- `isAvailable()`
- `getSupportedLanguages(callback)`
- `getPageLanguage(callback)`
- `setClickThrough(bool)`
- `translatePage(source, target, callback, root, options)`
- `restore()`
- `isTranslating()`
- `setCheckVisibility(bool)`

三参数 `translatePage` 回调按 Chromium 约定使用 `(progress, finished, errorCode)`。
`main.js` 暴露 `google.translate.TranslateService` 后，还会调用
`cr.googleTranslate.onTranslateElementLoad()`；Chrome 只有收到该就绪回调才会创建内部翻译库。

## 3. 文本节点翻译

自研客户端默认遍历 `document.body` 中可见、可编辑区域之外的文本节点：

- 跳过 `script/style/noscript/template/textarea/input/select/option/svg`；
- 尊重 `notranslate`、`skiptranslate`、`translate=no` 和对应 class；
- 跳过隐藏节点和 `contenteditable` 内容；
- 只写入 `node.nodeValue`，不使用 `innerHTML`、`outerHTML`、`eval` 或 `srcdoc`；
- 记录原始值，恢复时比较当前值，避免覆盖用户后续修改；
- 使用代数取消旧请求，防止迟到响应写入新页面；
- `MutationObserver` 以去抖方式处理新增文本，并避免观察自身写入。

每个批次发送纯文本：

```http
POST /translate_a/t?client=te_lib&sl=en&tl=zh-CN
Content-Type: application/x-www-form-urlencoded

q=Hello&q=World
```

响应：

```json
["你好", "世界"]
```

这种文本节点优先策略不生成 HTML 占位符，因此不会把 `<a i=N>` 字面量插入页面。

## 4. 语言列表

```http
GET /translate_a/l?client=te_lib
```

响应：

```json
{
  "sl": {"auto": "Detect language", "en": "English", "zh-CN": "Chinese (Simplified)"},
  "tl": {"en": "English", "zh-CN": "Chinese (Simplified)"}
}
```

带 `callback` 时返回 JSONP。回调名只接受标识符和点路径，并限制为安全字符。

## 5. Edge 请求

```http
POST https://edge.microsoft.com/translate/translatetext?from=&to=zh-Hans&isEnterpriseClient=false
Content-Type: application/json
User-Agent: ... Edg/130.0.0.0

["Hello", "World"]
```

HTML 请求额外添加 `textType=html`。

Edge 响应：

```json
[
  {"translations": [{"text": "你好", "to": "zh-Hans"}]},
  {"translations": [{"text": "世界", "to": "zh-Hans"}]}
]
```

本地只取每项的 `translations[0].text`，保持输入顺序。

## 6. 语言映射

| Chrome / Google | Edge |
|---|---|
| `auto` / 空源语言 | 空字符串 |
| `zh-CN`、`zh` | `zh-Hans` |
| `zh-TW`、`zh-HK` | `zh-Hant` |
| `iw` | `he` |
| `jw` | `jv` |
| `sr` | `sr-Cyrl` |
| `tl` | `fil` |
| `no` | `nb` |
| 其他 | 原样传递 |

Edge 当前拒绝以下目标语言，语言列表不会广告它们：

```text
ceb co eo gd fy haw hmn jw la ny su tg yi
```

显式源语言被 400 拒绝时，自动改用空 `from` 重试一次。

## 7. 请求限制

- HTTP 请求体：12 MiB；
- 单个请求最多 512 个 `q`；
- 单个请求最多 1,048,576 个 Unicode 字符；
- 语言代码最长 32 字符，只接受语言标签字符；
- 每批最多 90 段、45,000 字符；
- 单段超过批次上限仍单独发送；
- 本地并发上限 4；
- Edge 响应最多读取 12 MiB；
- 429/5xx 最多 3 次退避重试，支持 `Retry-After`；
- 批量 400 二分重试；单段 400 保留原文，但不会缓存为成功译文；
- 缓存最多 2,000 条、8 MiB；单条超过 64 KiB 不缓存；
- 关闭服务时清空缓存。

## 8. HTML 兼容路径

虽然自研客户端只发送纯文本，服务仍保留旧调用方的 HTML 兼容：

- `format=html`、`ctt=1`、`dom=1` 或 `<a i=` 占位符会返回
  `[[translated, source], ...]`；
- Edge 的 `textType=html` 当前只由 `format=html` 决定；
- 其他 HTML 标志只影响本地响应形状，避免把非原生调用方误判为已发送 HTML。

## 9. CORS、PNA 与 Local Network Access

本地服务对静态资源和翻译接口返回：

```text
Access-Control-Allow-Origin: *
Access-Control-Allow-Private-Network: true
```

翻译和语言列表接口处理 OPTIONS 预检。

程序优先把 `198.18.0.233` 添加到 IPv4 回环接口。该地址位于公网空间，通常不会触发
Chrome 的 Local Network Access 限制。回退到 `127.0.233.233` 或 `::1` 时，公共网站可能
需要用户授权。

## 10. 安全与隐私

- 不记录 `q`、查询字符串、页面正文、Cookie 或原始 Host；
- 语言代码和路径日志使用转义、长度限制和运行时轮转；
- 译文只作为 JSON 文本返回，客户端只写入文本节点；
- Edge 错误响应可能包含上游信息，但不会主动记录页面正文；
- Edge 端点是非公开接口，可能随时变化或限流。
