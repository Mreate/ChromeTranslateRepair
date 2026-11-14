# -*- coding: utf-8 -*-
"""
mitmproxy 插件：把 Chrome 自带整页翻译的请求"偷梁换柱"到 Edge(微软)翻译接口。

原理：
    Chrome 内置翻译在浏览器进程里请求
        https://translate.googleapis.com/translate_a/t?client=te_lib&...
    扩展 API 无法干预这个请求，但本地 HTTPS 中间人可以。
    本脚本拦截该请求 -> 调用 Edge 的 translatetext 接口 -> 把结果组装成
    Google 的 JSON 格式返回给 Chrome，Chrome 完全无感知。

启动：
    mitmproxy -s edge_bridge.py --listen-host 127.0.0.1 --listen-port 8080

Chrome 启动参数：
    --proxy-server=127.0.0.1:8080 --disable-quic
"""
import json
import urllib.error
import urllib.parse
import urllib.request

from mitmproxy import ctx, http

# Edge 浏览器前端实际使用的翻译端点（非公开接口，可能随时变动/限流）
EDGE_ENDPOINT = "https://edge.microsoft.com/translate/translatetext"

# Chrome 内置翻译用到的域名（不同版本可能用不同域名，都拦截）
TARGET_HOSTS = {
    "translate.googleapis.com",
    "translate-pa.googleapis.com",
}

# Google 语言代码 -> 微软语言代码
LANG_MAP = {
    "zh-CN": "zh-Hans",
    "zh-TW": "zh-Hant",
    "zh-HK": "zh-Hant",
    "zh": "zh-Hans",
    "iw": "he",     # 希伯来语旧代码
    "jv": "jv",
}

EDGE_UA = (
    "Mozilla/5.0 (Windows NT 10.0; Win64; x64) "
    "AppleWebKit/537.36 (KHTML, like Gecko) "
    "Chrome/130.0.0.0 Safari/537.36 Edg/130.0.0.0"
)


def map_lang(code, is_source=False):
    """把 Google 的语言代码映射成微软的；源语言 auto 映射为空串(自动检测)。"""
    if not code:
        return ""
    if is_source and code == "auto":
        return ""
    return LANG_MAP.get(code, code)


def edge_translate(texts, sl, tl, is_html):
    """调用 Edge 翻译接口，返回 (译文列表, 检测到的源语言)。"""
    params = {
        "from": map_lang(sl, is_source=True),
        "to": map_lang(tl) or "zh-Hans",
        "isEnterpriseClient": "false",
    }
    if is_html:
        # 微软接口支持保留 HTML 标签
        params["textType"] = "html"

    url = EDGE_ENDPOINT + "?" + urllib.parse.urlencode(params)
    req = urllib.request.Request(
        url,
        data=json.dumps(texts, ensure_ascii=False).encode("utf-8"),
        headers={"Content-Type": "application/json", "User-Agent": EDGE_UA},
        method="POST",
    )
    with urllib.request.urlopen(req, timeout=40) as resp:
        results = json.loads(resp.read().decode("utf-8"))

    translations = []
    detected = ""
    for item in results:
        translations.append(item["translations"][0]["text"])
        if not detected:
            detected = item.get("detectedLanguage", {}).get("language", "")
    return translations, detected


def build_google_response(originals, translations, detected, sl):
    """
    组装成 Google translate_a/t 的返回格式：
        [[["译文", "原文", null, null, 1], ...], null, "源语言"]
    Chrome 的 te_lib 只解析 sentences 部分，其余字段保持 null 即可。
    如果某个 Chrome 版本格式有变化，按 mitmproxy 里抓到的真实响应微调这里。
    """
    sentences = [
        [trans, orig, None, None, 1]
        for orig, trans in zip(originals, translations)
    ]
    src_lang = detected or ("" if sl == "auto" else sl)
    return [sentences, None, src_lang]


class EdgeTranslateBridge:
    def request(self, flow: http.HTTPFlow) -> None:
        host = flow.request.pretty_host.lower()
        if host not in TARGET_HOSTS:
            return

        path = urllib.parse.urlsplit(flow.request.url).path
        if not path.startswith("/translate_a/t"):
            # 其他请求（语言检测 /translate_a/l、静态资源等）不处理，直接放行
            return

        query = urllib.parse.parse_qs(urllib.parse.urlsplit(flow.request.url).query)
        sl = query.get("sl", ["auto"])[0]
        tl = query.get("tl", ["zh-CN"])[0]
        is_html = query.get("format", [""])[0] == "html"

        # q 参数既可能在 URL 里，也可能在 POST 的 form body 里（整页翻译一般是后者）
        body = urllib.parse.parse_qs(flow.request.get_text() or "")
        texts = body.get("q") or query.get("q") or []
        if not texts:
            return

        ctx.log.info(
            f"[edge-bridge] {host}{path} sl={sl} tl={tl} "
            f"html={is_html} 段数={len(texts)}"
        )

        try:
            translations, detected = edge_translate(texts, sl, tl, is_html)
        except (urllib.error.URLError, KeyError, IndexError, ValueError) as exc:
            ctx.log.error(f"[edge-bridge] Edge 接口调用失败: {exc}")
            flow.response = http.Response.make(
                502, b"Edge translate upstream error", {"Content-Type": "text/plain"}
            )
            return

        payload = build_google_response(texts, translations, detected, sl)
        flow.response = http.Response.make(
            200,
            json.dumps(payload, ensure_ascii=False).encode("utf-8"),
            {
                "Content-Type": "application/json; charset=utf-8",
                # te_lib 从页面/扩展上下文发 XHR，需要允许跨域
                "Access-Control-Allow-Origin": "*",
            },
        )


addons = [EdgeTranslateBridge()]
