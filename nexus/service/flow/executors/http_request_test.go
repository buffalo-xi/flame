package executors

import (
	"io"
	"net/http"
	"testing"
)

// buildHTTPRequest is the half of the http node that can be checked without a server: it is where url / method / params /
// headers / body_type are turned into the request the docs describe. The claims asserted here are the ones http.md makes.
func TestBuildHTTPRequestRendersAndDefaults(t *testing.T) {
	tmplCtx := map[string]interface{}{
		"input": map[string]interface{}{"host": "example.com", "q": "hello world", "token": "t0k"},
	}

	t.Run("url/method/params/headers", func(t *testing.T) {
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://{{.input.host}}/api",
			"params": []interface{}{
				map[string]interface{}{"key": "q", "value": "{{.input.q}}"},
				map[string]interface{}{"key": "", "value": "dropped"},
			},
			"headers": []interface{}{
				map[string]interface{}{"key": "X-Token", "value": "{{.input.token}}"},
			},
		}, tmplCtx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		if req.URL.Host != "example.com" || req.URL.Path != "/api" {
			t.Errorf("url = %s, want https://example.com/api", req.URL)
		}
		// An absent method means GET, as the doc's default column says.
		if req.Method != http.MethodGet {
			t.Errorf("method = %s, want GET", req.Method)
		}
		if got := req.URL.Query().Get("q"); got != "hello world" {
			t.Errorf("params q = %q, want the rendered template value", got)
		}
		if got := req.Header.Get("X-Token"); got != "t0k" {
			t.Errorf("header X-Token = %q, want t0k", got)
		}
	})

	t.Run("method override", func(t *testing.T) {
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://example.com", "method": "POST",
		}, tmplCtx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		if req.Method != http.MethodPost {
			t.Errorf("method = %s, want POST", req.Method)
		}
	})

	t.Run("body_type decides the default content type", func(t *testing.T) {
		cases := []struct {
			bodyType string
			body     string
			want     string
			wantBody string
		}{
			{"", `{"a":1}`, "application/json", `{"a":1}`},
			{"json", `{"a":1}`, "application/json", `{"a":1}`},
			{"form", "a=1", "application/x-www-form-urlencoded", "a=1"},
			{"other", `{"a":1}`, "", `{"a":1}`}, // only json / form are known; anything else leaves the header alone
		}
		for _, tc := range cases {
			req, err := buildHTTPRequest(map[string]interface{}{
				"url": "https://example.com", "method": "POST", "body": tc.body, "body_type": tc.bodyType,
			}, tmplCtx)
			if err != nil {
				t.Fatalf("body_type %q: buildHTTPRequest = %v", tc.bodyType, err)
			}
			if got := req.Header.Get("Content-Type"); got != tc.want {
				t.Errorf("body_type %q: Content-Type = %q, want %q", tc.bodyType, got, tc.want)
			}
			body, _ := io.ReadAll(req.Body)
			if string(body) != tc.wantBody {
				t.Errorf("body_type %q: body = %q, want %q", tc.bodyType, body, tc.wantBody)
			}
		}
	})

	t.Run("form body renders each pair then encodes it", func(t *testing.T) {
		// The stored form body is raw key=value pairs: a template in a value renders first, and the rendered
		// result is form-encoded afterwards, so "&", "=" and spaces in the value cannot break the body.
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://example.com", "method": "POST", "body_type": "form",
			"body": "q={{.input.q}}&raw=a%20b&empty=",
		}, tmplCtx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		body, _ := io.ReadAll(req.Body)
		if got, want := string(body), "q=hello+world&raw=a%2520b&empty="; got != want {
			t.Errorf("body = %q, want %q", got, want)
		}
	})

	t.Run("form body value with & and = is encoded after rendering", func(t *testing.T) {
		ctx := map[string]interface{}{
			"input": map[string]interface{}{"q": "a&b=c"},
		}
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://example.com", "method": "POST", "body_type": "form",
			"body": "q={{.input.q}}&fixed=1",
		}, ctx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		body, _ := io.ReadAll(req.Body)
		if got, want := string(body), "q=a%26b%3Dc&fixed=1"; got != want {
			t.Errorf("body = %q, want %q", got, want)
		}
	})

	t.Run("form body_fields keep a literal & in a value", func(t *testing.T) {
		// The raw body string splits on "&", so it cannot carry a literal "&" inside a value. body_fields holds the
		// pairs themselves (the form editor writes them), and the executor renders and encodes each one.
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://example.com", "method": "POST", "body_type": "form",
			"body_fields": []interface{}{
				map[string]interface{}{"key": "q", "value": "{{.input.q}}&b"},
				map[string]interface{}{"key": "", "value": "dropped"},
				map[string]interface{}{"key": "fixed", "value": "1"},
			},
		}, tmplCtx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		if got := req.Header.Get("Content-Type"); got != "application/x-www-form-urlencoded" {
			t.Errorf("Content-Type = %q, want application/x-www-form-urlencoded", got)
		}
		body, _ := io.ReadAll(req.Body)
		if got, want := string(body), "q=hello+world%26b&fixed=1"; got != want {
			t.Errorf("body = %q, want %q", got, want)
		}
	})

	t.Run("body_fields is only read for body_type form", func(t *testing.T) {
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://example.com", "method": "POST", "body_type": "json",
			"body":        `{"a":1}`,
			"body_fields": []interface{}{map[string]interface{}{"key": "a", "value": "1"}},
		}, tmplCtx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		body, _ := io.ReadAll(req.Body)
		if got := string(body); got != `{"a":1}` {
			t.Errorf("body = %q, want the json body untouched by body_fields", got)
		}
	})

	t.Run("an explicit content type wins", func(t *testing.T) {
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://example.com", "method": "POST", "body": "a=1",
			"headers": []interface{}{map[string]interface{}{"key": "Content-Type", "value": "text/plain"}},
		}, tmplCtx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		if got := req.Header.Get("Content-Type"); got != "text/plain" {
			t.Errorf("Content-Type = %q, want the explicit header", got)
		}
	})

	t.Run("no body means no content type", func(t *testing.T) {
		req, err := buildHTTPRequest(map[string]interface{}{
			"url": "https://example.com", "method": "POST",
		}, tmplCtx)
		if err != nil {
			t.Fatalf("buildHTTPRequest = %v", err)
		}
		if got := req.Header.Get("Content-Type"); got != "" {
			t.Errorf("Content-Type = %q, want empty when there is no body", got)
		}
	})

	t.Run("url is required", func(t *testing.T) {
		if _, err := buildHTTPRequest(map[string]interface{}{}, tmplCtx); err == nil {
			t.Fatal("buildHTTPRequest without url must fail")
		}
	})

	t.Run("a broken header or param template is an error", func(t *testing.T) {
		// It used to fall back to the raw text, silently sending a literal "{{ .input.x }}" to the server.
		for _, field := range []string{"headers", "params"} {
			_, err := buildHTTPRequest(map[string]interface{}{
				"url": "https://example.com",
				field: []interface{}{
					map[string]interface{}{"key": "X-Bad", "value": "{{.input.missing"},
				},
			}, tmplCtx)
			if err == nil {
				t.Errorf("%s with a broken template must fail, got nil", field)
			}
		}
	})
}
