package main

import (
	"context"
	"crypto/x509"
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"net/url"
	"os"
	"strings"
	"testing"
)

func TestMapEdgeLanguage(t *testing.T) {
	tests := []struct {
		code, source, want string
	}{
		{"auto", "source", ""},
		{"zh-CN", "target", "zh-Hans"},
		{"zh-TW", "target", "zh-Hant"},
		{"iw", "source", "he"},
		{"en", "source", "en"},
	}
	for _, test := range tests {
		if got := mapEdgeLanguage(test.code, test.source == "source"); got != test.want {
			t.Errorf("mapEdgeLanguage(%q) = %q, want %q", test.code, got, test.want)
		}
	}
}

func TestStaticAssets(t *testing.T) {
	server := httptest.NewServer(newHTTPHandler())
	defer server.Close()
	for _, path := range []string{
		"/translate_a/element.js",
		"/translate_static/js/element/main.js",
		"/translate_static/css/translateelement.css",
		"/translate_a/l?client=chrome",
		"/healthz",
	} {
		resp, err := http.Get(server.URL + path)
		if err != nil {
			t.Fatal(err)
		}
		body, _ := io.ReadAll(resp.Body)
		_ = resp.Body.Close()
		if resp.StatusCode != http.StatusOK || len(body) == 0 {
			t.Errorf("%s: status=%d bytes=%d", path, resp.StatusCode, len(body))
		}
	}
}

func TestTranslateHandlerProtocolConversion(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("from"); got != "" {
			t.Errorf("from = %q, want empty", got)
		}
		if got := r.URL.Query().Get("to"); got != "zh-Hans" {
			t.Errorf("to = %q, want zh-Hans", got)
		}
		if got := r.URL.Query().Get("textType"); got != "html" {
			t.Errorf("textType = %q, want html", got)
		}
		var input []string
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
		}
		if len(input) != 2 || input[0] != "Hello" || input[1] != "<b>World</b>" {
			t.Errorf("unexpected input: %#v", input)
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"translations":[{"text":"你好","to":"zh-Hans"}]},{"translations":[{"text":"<b>世界</b>","to":"zh-Hans"}]}]`)
	}))
	defer upstream.Close()
	oldEndpoint := edgeEndpointURL
	edgeEndpointURL = upstream.URL
	defer func() { edgeEndpointURL = oldEndpoint }()

	form := url.Values{}
	form.Add("q", "Hello")
	form.Add("q", "<b>World</b>")
	req := httptest.NewRequest(http.MethodPost,
		"/translate_a/t?client=te_lib&format=html&sl=auto&tl=zh-CN",
		strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	newHTTPHandler().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	// HTML responses use the Google shape: [translated, source] per segment.
	// The source is what lets the client map <a i=N> placeholders back to the
	// original inline elements instead of printing the tags as text.
	var translated [][2]string
	if err := json.Unmarshal(response.Body.Bytes(), &translated); err != nil {
		t.Fatal(err)
	}
	if len(translated) != 2 || translated[0][0] != "你好" || translated[0][1] != "Hello" ||
		translated[1][0] != "<b>世界</b>" || translated[1][1] != "<b>World</b>" {
		t.Fatalf("unexpected translation: %#v", translated)
	}
}

func TestTranslateHandlerPreservesPlaceholders(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"translations":[{"text":"<a i=1>Java Edition</a> 协议/数据包","to":"zh-Hans"}]}]`)
	}))
	defer upstream.Close()
	oldEndpoint := edgeEndpointURL
	edgeEndpointURL = upstream.URL
	defer func() { edgeEndpointURL = oldEndpoint }()

	source := `<a i=1>Java Edition</a> protocol/data pack (placeholder-test-42)`
	form := url.Values{}
	form.Set("q", source)
	form.Set("sl", "auto")
	form.Set("tl", "zh-CN")
	req := httptest.NewRequest(http.MethodPost, "/translate_a/t?client=te_lib", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	newHTTPHandler().ServeHTTP(response, req)
	if response.Code != http.StatusOK {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
	var pairs [][2]string
	if err := json.Unmarshal(response.Body.Bytes(), &pairs); err != nil {
		t.Fatal(err)
	}
	if len(pairs) != 1 || pairs[0][0] != "<a i=1>Java Edition</a> 协议/数据包" || pairs[0][1] != source {
		t.Fatalf("unexpected placeholder response: %#v", pairs)
	}
}

func TestCertificateGeneration(t *testing.T) {
	dir := t.TempDir()
	paths := certPaths(dir)
	if err := os.MkdirAll(dir, 0700); err != nil {
		t.Fatal(err)
	}
	// Legacy files must be removed; no private key may remain on disk.
	for _, path := range []string{paths.RootKey, paths.Cert, paths.Key} {
		if err := os.WriteFile(path, []byte("legacy"), 0600); err != nil {
			t.Fatal(err)
		}
	}

	bundle, err := PrepareCertificates(dir)
	if err != nil {
		t.Fatal(err)
	}
	if info, err := os.Stat(bundle.Paths.RootCert); err != nil || info.Size() == 0 {
		t.Fatalf("root certificate file: %v", err)
	}
	for _, path := range []string{paths.RootKey, paths.Cert, paths.Key} {
		if _, err := os.Stat(path); !os.IsNotExist(err) {
			t.Fatalf("private key file %s still exists: %v", path, err)
		}
	}
	if thumbprint := RootThumbprint(bundle.RootDER); len(thumbprint) != 40 {
		t.Fatalf("thumbprint = %q", thumbprint)
	}
	leaf, err := x509.ParseCertificate(bundle.Leaf.Certificate[0])
	if err != nil {
		t.Fatal(err)
	}
	if err := leaf.CheckSignatureFrom(bundle.RootCert); err != nil {
		t.Fatalf("leaf is not signed by root: %v", err)
	}
	if len(leaf.DNSNames) != 2 || leaf.DNSNames[0] != "translate.googleapis.com" || leaf.DNSNames[1] != "translate-pa.googleapis.com" {
		t.Fatalf("unexpected DNS names: %#v", leaf.DNSNames)
	}

	second, err := PrepareCertificates(dir)
	if err != nil {
		t.Fatal(err)
	}
	if second.RootCert.SerialNumber.Cmp(bundle.RootCert.SerialNumber) == 0 {
		t.Fatal("expected a new ephemeral root for each session")
	}
}

func TestLanguageListJSONPAndTargetFiltering(t *testing.T) {
	server := httptest.NewServer(newHTTPHandler())
	defer server.Close()

	resp, err := http.Get(server.URL + "/translate_a/l?callback=callback")
	if err != nil {
		t.Fatal(err)
	}
	body, _ := io.ReadAll(resp.Body)
	_ = resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("status = %d, body = %s", resp.StatusCode, body)
	}
	if !strings.HasPrefix(resp.Header.Get("Content-Type"), "application/javascript") {
		t.Fatalf("content type = %q", resp.Header.Get("Content-Type"))
	}
	text := strings.TrimSpace(string(body))
	if !strings.HasPrefix(text, "callback(") || !strings.HasSuffix(text, ");") {
		t.Fatalf("unexpected JSONP: %s", text)
	}
	payload := strings.TrimSuffix(strings.TrimPrefix(text, "callback("), ");")
	var list struct {
		SL map[string]string `json:"sl"`
		TL map[string]string `json:"tl"`
	}
	if err := json.Unmarshal([]byte(payload), &list); err != nil {
		t.Fatal(err)
	}
	if list.SL["ceb"] == "" {
		t.Error("Cebuano should remain selectable as a source language")
	}
	for _, code := range []string{"ceb", "haw", "hmn", "co", "gd", "ny", "su", "yi", "jw"} {
		if _, ok := list.TL[code]; ok {
			t.Errorf("unsupported Edge target %q must not be advertised", code)
		}
	}
	if list.TL["en"] == "" || list.TL["zh-CN"] == "" {
		t.Errorf("common targets missing: %#v", list.TL)
	}

	bad, err := http.Get(server.URL + "/translate_a/l?callback=bad%28%29")
	if err != nil {
		t.Fatal(err)
	}
	_ = bad.Body.Close()
	if bad.StatusCode != http.StatusBadRequest {
		t.Fatalf("invalid callback status = %d", bad.StatusCode)
	}
}

func TestCORSAndPrivateNetworkPreflight(t *testing.T) {
	handler := newHTTPHandler()
	for _, path := range []string{"/translate_a/t", "/translate_a/l"} {
		req := httptest.NewRequest(http.MethodOptions, path, nil)
		req.Header.Set("Origin", "https://example.com")
		req.Header.Set("Access-Control-Request-Private-Network", "true")
		response := httptest.NewRecorder()
		handler.ServeHTTP(response, req)
		if response.Code != http.StatusNoContent {
			t.Errorf("%s status = %d", path, response.Code)
		}
		if response.Header().Get("Access-Control-Allow-Origin") != "*" {
			t.Errorf("%s missing CORS origin", path)
		}
		if response.Header().Get("Access-Control-Allow-Private-Network") != "true" {
			t.Errorf("%s missing private-network permission", path)
		}
	}
}

func TestUnsupportedTargetRejected(t *testing.T) {
	form := url.Values{}
	form.Set("q", "Hello")
	form.Set("sl", "en")
	form.Set("tl", "ceb")
	req := httptest.NewRequest(http.MethodPost, "/translate_a/t", strings.NewReader(form.Encode()))
	req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
	response := httptest.NewRecorder()
	newHTTPHandler().ServeHTTP(response, req)
	if response.Code != http.StatusBadRequest {
		t.Fatalf("status = %d, body = %s", response.Code, response.Body.String())
	}
}

func TestEdgeSourceLanguageFallback(t *testing.T) {
	var fromValues []string
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		from := r.URL.Query().Get("from")
		fromValues = append(fromValues, from)
		if from != "" {
			http.Error(w, "unsupported source", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"translations":[{"text":"你好","to":"zh-Hans"}]}]`)
	}))
	defer upstream.Close()
	oldEndpoint := edgeEndpointURL
	edgeEndpointURL = upstream.URL
	defer func() { edgeEndpointURL = oldEndpoint }()

	got, err := edgeBatch(context.Background(), []string{"Hello"}, "ceb", "zh-CN", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 1 || got[0] != "你好" {
		t.Fatalf("unexpected translation: %#v", got)
	}
	if len(fromValues) != 2 || fromValues[0] != "ceb" || fromValues[1] != "" {
		t.Fatalf("unexpected from sequence: %#v", fromValues)
	}
}

func TestEdgeTranslationCache(t *testing.T) {
	calls := 0
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"translations":[{"text":"缓存译文","to":"zh-Hans"}]}]`)
	}))
	defer upstream.Close()
	oldEndpoint := edgeEndpointURL
	edgeEndpointURL = upstream.URL
	defer func() { edgeEndpointURL = oldEndpoint }()

	text := "cache-test-α"
	first, err := edgeTranslate(context.Background(), []string{text}, "auto", "zh-CN", false)
	if err != nil {
		t.Fatal(err)
	}
	second, err := edgeTranslate(context.Background(), []string{text}, "auto", "zh-CN", false)
	if err != nil {
		t.Fatal(err)
	}
	if calls != 1 {
		t.Fatalf("Edge calls = %d, want 1", calls)
	}
	if len(first) != 1 || first[0] != "缓存译文" || len(second) != 1 || second[0] != "缓存译文" {
		t.Fatalf("unexpected results: %#v %#v", first, second)
	}
}

func TestEdgeBatchSplitsBadSegment(t *testing.T) {
	upstream := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var input []string
		if err := json.NewDecoder(r.Body).Decode(&input); err != nil {
			t.Error(err)
			return
		}
		if len(input) != 1 || input[0] == "bad" {
			http.Error(w, "bad batch", http.StatusBadRequest)
			return
		}
		w.Header().Set("Content-Type", "application/json")
		_, _ = io.WriteString(w, `[{"translations":[{"text":"translated","to":"zh-Hans"}]}]`)
	}))
	defer upstream.Close()
	oldEndpoint := edgeEndpointURL
	edgeEndpointURL = upstream.URL
	defer func() { edgeEndpointURL = oldEndpoint }()

	got, err := edgeBatch(context.Background(), []string{"good", "bad"}, "auto", "zh-CN", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] != "translated" || got[1] != "bad" {
		t.Fatalf("unexpected translations: %#v", got)
	}
}

func TestLiveEdgeTranslation(t *testing.T) {
	if os.Getenv("CTR_LIVE_TEST") != "1" {
		t.Skip("set CTR_LIVE_TEST=1 to call the real Edge endpoint")
	}
	got, err := edgeTranslate(context.Background(), []string{"Hello world", "Good morning"}, "auto", "zh-CN", false)
	if err != nil {
		t.Fatal(err)
	}
	if len(got) != 2 || got[0] == "" || got[1] == "" {
		t.Fatalf("unexpected translations: %#v", got)
	}
	t.Logf("translations: %#v", got)
}
