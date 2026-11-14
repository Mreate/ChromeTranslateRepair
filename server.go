package main

import (
	"bytes"
	"context"
	"embed"
	"encoding/json"
	"fmt"
	"io"
	"log"
	"net"
	"net/http"
	"net/url"
	"regexp"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"
)

const (
	edgeEndpoint               = "https://edge.microsoft.com/translate/translatetext"
	maxConcurrentTranslations  = 4
	maxTranslationItems        = 90
	maxTranslationChars        = 45000
	maxTranslationResponseSize = 12 << 20
	maxEdgeAttempts            = 3
	maxCachedSegments          = 2000
)

var edgeEndpointURL = edgeEndpoint

//go:embed assets/static/v1
var translateAssets embed.FS

var edgeHTTPClient = &http.Client{
	Timeout: 60 * time.Second,
	Transport: &http.Transport{
		// 不读取 HTTP_PROXY 等环境变量；加速器开启 TUN 时仍可按其规则直连 Edge。
		Proxy:               nil,
		DialContext:         (&net.Dialer{Timeout: 15 * time.Second, KeepAlive: 30 * time.Second}).DialContext,
		ForceAttemptHTTP2:   true,
		MaxIdleConns:        16,
		MaxIdleConnsPerHost: maxConcurrentTranslations,
		IdleConnTimeout:     90 * time.Second,
		TLSHandshakeTimeout: 15 * time.Second,
	},
}

var translateSlots = make(chan struct{}, maxConcurrentTranslations)

// Scrolling a large page causes Chrome to translate more text nodes. Reusing
// identical segments avoids hammering Edge and makes later scroll passes fast.
type segmentCache struct {
	mu     sync.Mutex
	values map[string]string
	order  []string
	max    int
}

var translatedSegments = &segmentCache{values: make(map[string]string), max: maxCachedSegments}

func segmentKey(source, target string, html bool, text string) string {
	return source + "\x00" + target + "\x00" + strconv.FormatBool(html) + "\x00" + text
}

func (c *segmentCache) get(key string) (string, bool) {
	c.mu.Lock()
	defer c.mu.Unlock()
	value, ok := c.values[key]
	return value, ok
}

func (c *segmentCache) put(key, value string) {
	c.mu.Lock()
	defer c.mu.Unlock()
	if _, exists := c.values[key]; exists {
		c.values[key] = value
		return
	}
	if len(c.order) >= c.max {
		oldest := c.order[0]
		c.order = c.order[1:]
		delete(c.values, oldest)
	}
	c.values[key] = value
	c.order = append(c.order, key)
}

func assetHandler(assetPath, contentType string) http.HandlerFunc {
	return func(w http.ResponseWriter, _ *http.Request) {
		data, err := translateAssets.ReadFile(assetPath)
		if err != nil {
			http.Error(w, "asset not found", http.StatusNotFound)
			return
		}
		w.Header().Set("Content-Type", contentType)
		w.Header().Set("Access-Control-Allow-Origin", "*")
		w.Header().Set("Access-Control-Allow-Private-Network", "true")
		// The URL is fixed, so a one-day cache would keep an old script after
		// an application update. Revalidate instead; the asset is small.
		w.Header().Set("Cache-Control", "no-cache")
		w.Header().Set("X-Content-Type-Options", "nosniff")
		_, _ = w.Write(data)
	}
}

var chromiumLanguages = []string{
	"af", "am", "ar", "az", "be", "bg", "bn", "bs", "ca", "ceb", "co", "cs", "cy", "da", "de",
	"el", "en", "eo", "es", "et", "eu", "fa", "fi", "fr", "fy", "ga", "gd", "gl", "gu", "ha", "haw",
	"hi", "hmn", "hr", "ht", "hu", "hy", "id", "ig", "is", "it", "iw", "ja", "jw", "ka", "kk", "km",
	"kn", "ko", "ku", "ky", "la", "lb", "lo", "lt", "lv", "mg", "mi", "mk", "ml", "mn", "mr", "ms",
	"mt", "my", "ne", "nl", "no", "ny", "or", "pa", "pl", "ps", "pt", "ro", "ru", "rw", "sd", "si",
	"sk", "sl", "sm", "sn", "so", "sq", "sr", "st", "su", "sv", "sw", "ta", "te", "tg", "th", "tk",
	"tl", "tr", "tt", "ug", "uk", "ur", "uz", "vi", "xh", "yi", "yo", "zh-CN", "zh-TW", "zu",
}

// Edge's translatetext endpoint rejects these as target languages with HTTP
// 400 (verified 2026-11). Keep them as source languages; edgeBatch retries an
// unsupported source with auto-detection.
var edgeUnsupportedTargets = map[string]bool{
	"ceb": true, "co": true, "eo": true, "gd": true, "fy": true, "haw": true,
	"hmn": true, "jw": true, "la": true, "ny": true, "su": true, "tg": true, "yi": true,
}

var languageNames = map[string]string{
	"auto": "Detect language", "en": "English", "zh-CN": "Chinese (Simplified)", "zh-TW": "Chinese (Traditional)",
	"ja": "Japanese", "ko": "Korean", "fr": "French", "de": "German", "es": "Spanish", "ru": "Russian",
	"it": "Italian", "pt": "Portuguese", "nl": "Dutch", "ar": "Arabic", "hi": "Hindi", "th": "Thai",
	"vi": "Vietnamese", "id": "Indonesian", "ms": "Malay", "tr": "Turkish", "pl": "Polish", "uk": "Ukrainian",
}

var jsonpCallbackPattern = regexp.MustCompile(`^[A-Za-z_$][A-Za-z0-9_$.]*$`)

// containsTranslatePlaceholder reports whether Chromium's page translator
// included inline-element placeholders such as <a i=1>...</a> from
// translateelement.js. Those placeholders must come back to the client with
// the original source attached, otherwise the client applies the tagged text
// as plain text and the page shows a literal "<a i=1>".
func containsTranslatePlaceholder(texts []string) bool {
	for _, text := range texts {
		if strings.Contains(text, "<a i=") || strings.Contains(text, "&lt;a i=") {
			return true
		}
	}
	return false
}

func languageListHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")
	w.Header().Set("X-Content-Type-Options", "nosniff")
	w.Header().Set("Cache-Control", "no-cache")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "content-type")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodGet && r.Method != http.MethodHead {
		w.Header().Set("Allow", "GET, HEAD, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	type languageList struct {
		SL map[string]string `json:"sl"`
		TL map[string]string `json:"tl"`
	}
	list := languageList{SL: map[string]string{"auto": "Detect language"}, TL: make(map[string]string)}
	for _, code := range chromiumLanguages {
		name := languageNames[code]
		if name == "" {
			name = code
		}
		list.SL[code] = name
		if !edgeUnsupportedTargets[code] {
			list.TL[code] = name
		}
	}

	// Brave's bundled script requests the supported-language list through a
	// sandboxed iframe using a callback parameter, not through XHR.
	if callback := r.URL.Query().Get("callback"); callback != "" {
		if !jsonpCallbackPattern.MatchString(callback) {
			http.Error(w, "invalid callback", http.StatusBadRequest)
			return
		}
		data, err := json.Marshal(list)
		if err != nil {
			http.Error(w, "encoding failed", http.StatusInternalServerError)
			return
		}
		w.Header().Set("Content-Type", "application/javascript; charset=utf-8")
		_, _ = fmt.Fprintf(w, "%s(%s);", callback, data)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Set("Cache-Control", "no-cache")
	_ = json.NewEncoder(w).Encode(list)
}

func mapEdgeLanguage(code string, source bool) string {
	if source && (code == "" || code == "auto") {
		return ""
	}
	switch code {
	case "zh-CN", "zh":
		return "zh-Hans"
	case "zh-TW", "zh-HK":
		return "zh-Hant"
	case "iw":
		return "he"
	case "jw":
		return "jv"
	case "sr":
		return "sr-Cyrl"
	case "tl":
		return "fil"
	case "no":
		return "nb"
	default:
		return code
	}
}

type edgeResponseItem struct {
	Translations []struct {
		Text string `json:"text"`
		To   string `json:"to"`
	} `json:"translations"`
}

type edgeHTTPError struct {
	statusCode int
	status     string
	body       string
}

func (e *edgeHTTPError) Error() string {
	return fmt.Sprintf("Edge 返回 %s：%s", e.status, e.body)
}

func edgeBatchRequest(ctx context.Context, texts []string, source, target string, html bool) ([]string, error) {
	query := url.Values{}
	query.Set("from", mapEdgeLanguage(source, true))
	query.Set("to", mapEdgeLanguage(target, false))
	query.Set("isEnterpriseClient", "false")
	if html {
		query.Set("textType", "html")
	}
	body, err := json.Marshal(texts)
	if err != nil {
		return nil, err
	}
	endpoint := edgeEndpointURL + "?" + query.Encode()

	var lastErr error
	delay := 500 * time.Millisecond
	for attempt := 0; attempt < maxEdgeAttempts; attempt++ {
		req, reqErr := http.NewRequestWithContext(ctx, http.MethodPost, endpoint, bytes.NewReader(body))
		if reqErr != nil {
			return nil, reqErr
		}
		req.Header.Set("Content-Type", "application/json")
		req.Header.Set("User-Agent", "Mozilla/5.0 (Windows NT 10.0; Win64; x64) AppleWebKit/537.36 (KHTML, like Gecko) Chrome/130.0.0.0 Safari/537.36 Edg/130.0.0.0")
		resp, doErr := edgeHTTPClient.Do(req)
		if doErr != nil {
			lastErr = doErr
		} else {
			responseBody, readErr := io.ReadAll(io.LimitReader(resp.Body, maxTranslationResponseSize))
			_ = resp.Body.Close()
			if readErr != nil {
				return nil, readErr
			}
			if resp.StatusCode == http.StatusOK {
				var items []edgeResponseItem
				if err = json.Unmarshal(responseBody, &items); err != nil {
					return nil, fmt.Errorf("解析 Edge 响应失败：%w", err)
				}
				if len(items) != len(texts) {
					return nil, fmt.Errorf("Edge 返回数量不匹配：输入 %d，输出 %d", len(texts), len(items))
				}
				translations := make([]string, len(items))
				for i, item := range items {
					if len(item.Translations) == 0 {
						return nil, fmt.Errorf("Edge 第 %d 项没有译文", i)
					}
					translations[i] = item.Translations[0].Text
				}
				return translations, nil
			}
			message := strings.TrimSpace(string(responseBody))
			if len(message) > 500 {
				message = message[:500]
			}
			lastErr = &edgeHTTPError{statusCode: resp.StatusCode, status: resp.Status, body: message}
			if resp.StatusCode != http.StatusTooManyRequests && resp.StatusCode < 500 {
				return nil, lastErr
			}
			if retryAfter := resp.Header.Get("Retry-After"); retryAfter != "" {
				if seconds, parseErr := strconv.Atoi(strings.TrimSpace(retryAfter)); parseErr == nil && seconds > 0 {
					delay = time.Duration(seconds) * time.Second
					if delay > 10*time.Second {
						delay = 10 * time.Second
					}
				}
			}
		}
		if attempt+1 < maxEdgeAttempts {
			if delay < 500*time.Millisecond {
				delay = 500 * time.Millisecond
			}
			select {
			case <-ctx.Done():
				return nil, ctx.Err()
			case <-time.After(delay):
			}
			delay *= 2
		}
	}
	if lastErr == nil {
		lastErr = fmt.Errorf("Edge 请求失败")
	}
	return nil, lastErr
}

func edgeBatch(ctx context.Context, texts []string, source, target string, html bool) ([]string, error) {
	translations, err := edgeBatchRequest(ctx, texts, source, target, html)
	if err != nil {
		if httpErr, ok := err.(*edgeHTTPError); ok && httpErr.statusCode == http.StatusBadRequest &&
			source != "" && source != "auto" {
			log.Printf("Edge 拒绝源语言 %q，改用自动检测重试", source)
			translations, err = edgeBatchRequest(ctx, texts, "", target, html)
		}
	}
	if err == nil {
		return translations, nil
	}
	httpErr, isHTTP := err.(*edgeHTTPError)
	if isHTTP && httpErr.statusCode == http.StatusBadRequest {
		if len(texts) > 1 {
			middle := len(texts) / 2
			left, leftErr := edgeBatch(ctx, texts[:middle], source, target, html)
			if leftErr != nil {
				return nil, leftErr
			}
			right, rightErr := edgeBatch(ctx, texts[middle:], source, target, html)
			if rightErr != nil {
				return nil, rightErr
			}
			return append(left, right...), nil
		}
		// One segment may contain markup Edge dislikes. Leave that segment
		// untranslated instead of failing the whole Chromium request.
		log.Printf("Edge 拒绝单个文本片段，保留原文：%s", httpErr.body)
		return []string{texts[0]}, nil
	}
	return nil, err
}

func edgeTranslate(ctx context.Context, texts []string, source, target string, html bool) ([]string, error) {
	result := make([]string, len(texts))
	missing := make([]int, 0, len(texts))
	for i, text := range texts {
		key := segmentKey(source, target, html, text)
		if cached, ok := translatedSegments.get(key); ok {
			result[i] = cached
			continue
		}
		missing = append(missing, i)
	}
	if len(missing) == 0 {
		return result, nil
	}

	// 避免单次请求过大；保持每个分片内及分片间的返回顺序。
	for start := 0; start < len(missing); {
		end, chars := start, 0
		for end < len(missing) && end-start < maxTranslationItems {
			text := texts[missing[end]]
			length := utf8.RuneCountInString(text)
			if end > start && chars+length > maxTranslationChars {
				break
			}
			chars += length
			end++
		}
		batchTexts := make([]string, 0, end-start)
		batchIndexes := make([]int, 0, end-start)
		for _, index := range missing[start:end] {
			batchTexts = append(batchTexts, texts[index])
			batchIndexes = append(batchIndexes, index)
		}
		translated, err := edgeBatch(ctx, batchTexts, source, target, html)
		if err != nil {
			return nil, err
		}
		for i, index := range batchIndexes {
			result[index] = translated[i]
			translatedSegments.put(segmentKey(source, target, html, texts[index]), translated[i])
		}
		start = end
	}
	return result, nil
}

func translateHandler(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Access-Control-Allow-Origin", "*")
	w.Header().Set("Access-Control-Allow-Private-Network", "true")
	if r.Method == http.MethodOptions {
		w.Header().Set("Access-Control-Allow-Methods", "POST, GET, OPTIONS")
		w.Header().Set("Access-Control-Allow-Headers", "content-type")
		w.Header().Set("Access-Control-Max-Age", "600")
		w.WriteHeader(http.StatusNoContent)
		return
	}
	if r.Method != http.MethodPost && r.Method != http.MethodGet {
		w.Header().Set("Allow", "POST, GET, OPTIONS")
		http.Error(w, "method not allowed", http.StatusMethodNotAllowed)
		return
	}
	r.Body = http.MaxBytesReader(w, r.Body, maxTranslationResponseSize)
	if err := r.ParseForm(); err != nil {
		http.Error(w, "invalid form: "+err.Error(), http.StatusBadRequest)
		return
	}
	texts := r.PostForm["q"]
	if len(texts) == 0 {
		texts = r.Form["q"]
	}
	if len(texts) == 0 {
		http.Error(w, "missing q parameter", http.StatusBadRequest)
		return
	}
	source, target := r.Form.Get("sl"), r.Form.Get("tl")
	if source == "" {
		source = "auto"
	}
	if target == "" || target == "auto" {
		http.Error(w, "missing or invalid tl parameter", http.StatusBadRequest)
		return
	}
	if edgeUnsupportedTargets[target] {
		http.Error(w, "Edge does not support target language: "+target, http.StatusBadRequest)
		return
	}

	select {
	case translateSlots <- struct{}{}:
		defer func() { <-translateSlots }()
	case <-r.Context().Done():
		return
	}

	log.Printf("翻译请求：%s -> %s，%d 段", source, target, len(texts))
	translated, err := edgeTranslate(r.Context(), texts, source, target, r.Form.Get("format") == "html")
	if err != nil {
		log.Printf("Edge 翻译失败：%v", err)
		http.Error(w, "Edge translation failed: "+err.Error(), http.StatusBadGateway)
		return
	}
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	if containsTranslatePlaceholder(texts) || r.Form.Get("format") == "html" ||
		r.Form.Get("ctt") == "1" || r.Form.Get("dom") == "1" {
		// Chromium's page translator expects the Google response shape for
		// HTML requests: [translatedText, sourceText] per segment. The source
		// carries the original <a i=N> placeholders that let the client map
		// translated inline text back to the existing <a> elements.
		pairs := make([][2]string, len(translated))
		for i := range translated {
			pairs[i] = [2]string{translated[i], texts[i]}
		}
		_ = json.NewEncoder(w).Encode(pairs)
		return
	}
	// Brave 的 element.js 直接使用字符串数组，并转换为 Chromium 内部结果。
	_ = json.NewEncoder(w).Encode(translated)
}

type statusRecorder struct {
	http.ResponseWriter
	status int
	wrote  bool
}

func (r *statusRecorder) WriteHeader(code int) {
	if r.wrote {
		return
	}
	r.status = code
	r.wrote = true
	r.ResponseWriter.WriteHeader(code)
}

func (r *statusRecorder) Write(data []byte) (int, error) {
	if !r.wrote {
		r.WriteHeader(http.StatusOK)
	}
	return r.ResponseWriter.Write(data)
}

// requestLogging is intentionally path-only: GET translation requests carry
// page text in the query string and must not end up in portable.log.
func requestLogging(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		start := time.Now()
		recorder := &statusRecorder{ResponseWriter: w, status: http.StatusOK}
		next.ServeHTTP(recorder, r)
		log.Printf("HTTP %s %s%s -> %d (%s)",
			r.Method, r.Host, r.URL.Path, recorder.status, time.Since(start).Round(time.Millisecond))
	})
}

func newHTTPHandler() http.Handler {
	mux := http.NewServeMux()
	mux.HandleFunc("/translate_a/t", translateHandler)
	mux.HandleFunc("/translate_a/l", languageListHandler)
	mux.HandleFunc("/healthz", func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("Content-Type", "text/plain; charset=utf-8")
		_, _ = io.WriteString(w, "ok")
	})

	element := assetHandler("assets/static/v1/element.js", "application/javascript; charset=utf-8")
	mainJS := assetHandler("assets/static/v1/js/element/main.js", "application/javascript; charset=utf-8")
	css := assetHandler("assets/static/v1/css/translateelement.css", "text/css; charset=utf-8")
	mux.HandleFunc("/translate_a/element.js", element)
	mux.HandleFunc("/static/v1/element.js", element)
	mux.HandleFunc("/translate_static/js/element/main.js", mainJS)
	mux.HandleFunc("/static/v1/js/element/main.js", mainJS)
	mux.HandleFunc("/translate_static/css/translateelement.css", css)
	mux.HandleFunc("/static/v1/css/translateelement.css", css)
	return requestLogging(mux)
}
