# Chrome 翻译接口与 Edge 翻译接口协议对比

本文说明本项目的本地 HTTPS 服务如何接收 Chrome 自带翻译的请求，并把它转换成
Microsoft Edge `translatetext` 请求。代码位置：`server.go`。

## 1. 总览

| 项目 | Chrome 侧 | Edge 侧 |
|---|---|---|
| 协议 | HTTP POST 表单 / JSONP | HTTPS POST JSON |
| 翻译接口 | `/translate_a/t` | `/translate/translatetext` |
| 语言列表 | `/translate_a/l` | 无（本地维护语言表） |
| 请求体 | `application/x-www-form-urlencoded`，多个 `q` | JSON 字符串数组 |
| 响应体 | HTML 段：`[translated, source]` 对；纯文本：扁平字符串数组 | 对象数组，含 `translations[].text` |
| 源语言 | `sl=auto/en/...` | `from=` 空表示自动检测 |
| HTML | `format=html` | `textType=html` |
| 认证 | 无 | `isEnterpriseClient=false`，无密钥 |
| 错误状态 | 400（参数）、502（上游） | 400/429/5xx |

Chrome 157 仍使用 `https://translate.googleapis.com/translate_a/element.js`
加载翻译脚本；脚本进一步请求：

```text
/translate_static/js/element/main.js
/translate_static/css/translateelement.css
/translate_a/t
/translate_a/l
```

## 2. Chrome `/translate_a/t` 请求

示例（Chrome 发出的核心字段）：

```http
POST /translate_a/t?client=te_lib&format=html&sl=en&tl=zh-CN HTTP/1.1
Host: translate.googleapis.com
Content-Type: application/x-www-form-urlencoded

q=Hello+world&q=%3Cb%3EWorld%3C%2Fb%3E
```

关键字段：

- `q`：可重复，每个值是一段文本/HTML；
- `sl`：源语言，`auto` 表示自动检测；
- `tl`：目标语言，例如 `zh-CN`；
- `format=html`：表示输入是 HTML 片段；
- `client=te_lib`：Chrome 翻译库的客户端标识；
- Chrome 还可能带 `anno`、`v`、`key`、`logld`、`tc`、`sr`、`tk`、`mode` 等字段，
  本项目不需要解析它们。

本项目对 **HTML 段**返回 Google 原生风格的 `[translated, source]` 对：

```json
[["你好，世界", "Hello world"], ["<b>世界</b>", "<b>World</b>"]]
```

`source` 必须保留 Chromium 生成的 `<a i=N>...</a>` 行内占位符。Chrome/Brave
的 `element.js` 需要用它把译文重新映射回原来的 `<a>` 节点；只返回
`translated` 字符串时，某些页面会把 `<a i=1>` 当成普通文本显示出来。
纯文本请求仍返回扁平字符串数组：

```json
["你好，世界", "世界"]
```

两种形状都由 `element.js` 的 `Uo`/`Vo` 解析器处理；HTML 路径必须带 `source`。
`/translate_a/t` 的 HTML 判定依据包括 `format=html`、`ctt=1`、`dom=1`，以及
`q` 中是否出现 `<a i=` 占位符。

## 3. Chrome `/translate_a/l` 语言列表

Brave 脚本通过一个沙箱 iframe 请求语言列表，使用 JSONP：

```http
GET /translate_a/l?client=te_lib&callback=callback HTTP/1.1
```

本地响应：

```javascript
callback({
  "sl": {"auto":"Detect language","en":"English","zh-CN":"Chinese (Simplified)", ...},
  "tl": {"en":"English","zh-CN":"Chinese (Simplified)", ...}
});
```

- `sl` 包含 `auto`；
- `tl` 会过滤掉 Edge 实测不支持的目标语言；
- 无 `callback` 时返回普通 JSON（用于 Chrome 原生请求/调试）。

## 4. Edge `translatetext` 请求

示例：

```http
POST https://edge.microsoft.com/translate/translatetext?from=&to=zh-Hans&isEnterpriseClient=false&textType=html HTTP/1.1
Content-Type: application/json
User-Agent: Mozilla/5.0 ... Edg/130.0.0.0

["Hello world", "<b>World</b>"]
```

- `from=` 空字符串表示自动检测；
- `to` 使用微软语言代码；
- `textType=html` 保留 HTML 标签；
- `isEnterpriseClient=false` 使用浏览器前端接口；
- 没有 API key/Authorization。

Edge 响应示例：

```json
[
  {
    "detectedLanguage": {"language": "en", "score": 0.9},
    "translations": [
      {
        "text": "你好，世界",
        "to": "zh-Hans",
        "sentLen": {"srcSentLen": [12], "transSentLen": [5]}
      }
    ]
  },
  {
    "detectedLanguage": {"language": "en", "score": 0.99},
    "translations": [
      {"text": "<b>世界</b>", "to": "zh-Hans"}
    ]
  }
]
```

本项目只取每个对象的 `translations[0].text`，丢弃 `detectedLanguage` 和
`sentLen`；返回顺序与输入数组一致。

## 5. 语言代码映射

| Chrome/Google | Edge |
|---|---|
| `auto` / 空源语言 | 空字符串（自动检测） |
| `zh-CN`、`zh` | `zh-Hans` |
| `zh-TW`、`zh-HK` | `zh-Hant` |
| `iw` | `he` |
| `jw` | `jv` |
| `sr` | `sr-Cyrl` |
| `tl` | `fil` |
| `no` | `nb` |
| 其他 | 原样传递 |

Edge 的 `translatetext` 与 Chrome 支持的语言集合并不完全一致。当前实测
（2026-11）不支持作为目标语言：

```text
ceb co eo gd fy haw hmn jw la ny su tg yi
```

这些代码仍保留在源语言列表中；如果 Edge 拒绝显式源语言，`edgeBatch` 会再用
`from=`（自动检测）重试。目标语言在进入 Edge 前由 `edgeUnsupportedTargets`
过滤/拒绝。

## 6. 转换流程

```text
Chrome POST form
  │  ParseForm -> q[] / sl / tl / format
  ▼
语言代码映射 mapEdgeLanguage
  │  auto -> ""，zh-CN -> zh-Hans，...
  ▼
按 90 段 / 45000 字符分片 edgeTranslate
  │  查询本地 segmentCache，跳过已翻译文本
  ▼
edgeBatch
  │  POST JSON 数组到 Edge
  │  429/5xx：最多 3 次，指数退避并读取 Retry-After
  │  400 批量失败：二分重试；单段失败保留原文
  ▼
提取 translations[0].text
  │  写回缓存，保持顺序
  ▼
返回 ["译文1","译文2",...] 给 Chrome 脚本
```

### 分批与大小

- 每次 Edge 请求最多 90 段、45000 个 Unicode 字符；
- 单个文本超过上限时仍会单独发送；
- Chrome 请求体上限 12 MiB；
- Edge 响应读取上限 12 MiB；
- 本地并发上限 4（`translateSlots`），避免触发 Edge 限流。

### HTML

- Chrome `format=html` → Edge `textType=html`；
- 普通文本不带 `textType`；
- Edge 返回的 HTML 直接放回字符串数组，不额外转义。

### 错误处理

| 场景 | 本项目行为 |
|---|---|
| 缺少 `q` / `tl` | 400 |
| 目标语言被 Edge 明确拒绝 | 400 |
| 源语言被拒绝 | 自动检测重试 |
| 批量 400 | 二分片段重试 |
| 单段 400 | 保留原文，不失败整页 |
| 429/5xx | 最多 3 次退避重试 |
| 其他上游失败 | 502 给 Chrome，Chrome 显示重试 |

## 7. Chrome 原生流程与本地适配

Chrome 157 的 `chrome.dll` 仍然包含：

```text
https://translate.googleapis.com/translate_a/element.js
cr.googleTranslate.onTranslateElementLoad
cr.googleTranslate.onLoadCSS
cr.googleTranslate.onLoadJavascript
```

原生流程加载本项目的 `element.js`，脚本再加载 `main.js` 并使用
`/translate_a/t`。HTML 段的响应需要使用 `[translated, source]` 对，以便脚本
把 `<a i=N>` 占位符映射回页面现有的行内元素；纯文本段可以继续使用扁平数组。

Chrome 还包含以下原生路径，本项目当前未实现：

- `translate-pa.googleapis.com/v1/supportedLanguages`
- `translate-pa.googleapis.com/v1/translateHtml`（部分/上下文翻译）
- `/translate_a/single`（脚本中的备用路径）
- `/translate_static/img/*`（图片资源）

未知路径会返回 404，并由请求日志记录 host/path/status，便于按真实 Chrome 请求补齐。

## 8. CORS、PNA 与 Local Network Access

- 本地服务和静态资源设置 `Access-Control-Allow-Origin: *` 与
  `Access-Control-Allow-Private-Network: true`；
- `/translate_a/t`、`/translate_a/l` 处理 OPTIONS 预检；
- Chrome 142+ 的 **Local Network Access（LNA）** 会限制公网页面访问回环地址
  （`127.0.0.0/8`）。本项目优先把 `198.18.0.233` 添加到回环接口，使用公网地址
  空间绕过 LNA；失败时回退到 `127.0.233.233`，此时需要用户在站点设置中允许
  “本地网络访问”。

## 9. 重要限制

- Edge `translatetext` 是浏览器内部非公开端点，可能限流、变更或要求新参数；
- Edge 不保证支持所有 Chrome 语言；
- 项目不保存 `detectedLanguage`，Chrome UI 的“检测到的语言”可能显示为原始
  源语言或未知；
- 翻译质量、HTML 保留行为由 Edge 决定；行内元素是否恢复取决于 `element.js`
  能否用 `source` 中的 `<a i=N>` 占位符完成映射；
- 当前实现不实现 Google 官方 API 的嵌套响应格式，也不代理 Google 翻译网页；
- 若 Chrome 更新翻译脚本约定，需同步更新 `assets/static/v1/`。
