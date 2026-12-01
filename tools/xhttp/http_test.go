package xhttp

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/gin-gonic/gin"
)

func newCtx() (*gin.Context, *httptest.ResponseRecorder) {
	gin.SetMode(gin.TestMode)
	rec := httptest.NewRecorder()
	c, _ := gin.CreateTestContext(rec)
	c.Request = httptest.NewRequest(http.MethodPost, "/probe", nil)
	return c, rec
}

func decode(t *testing.T, rec *httptest.ResponseRecorder) map[string]interface{} {
	t.Helper()
	var body map[string]interface{}
	if err := json.Unmarshal(rec.Body.Bytes(), &body); err != nil {
		t.Fatalf("the envelope is not valid JSON: %v", err)
	}
	return body
}

// The status is the only place a business outcome is stated: an intermediary sees just the status, a client
// renders the body. If the two ever disagreed, a proxy would log a failure as a success and an alerting rule
// would go quiet — which is what an always-200 envelope did.
func TestBusinessStatusCarriesTheOutcome(t *testing.T) {
	cases := []struct {
		name   string
		emit   func(*gin.Context)
		status int
		// code is the business code the body must carry ("" = a success, which carries none).
		code string
	}{
		{"success", func(c *gin.Context) { OkJSON(c, "ok", nil, "") }, http.StatusOK, ""},
		{"business error", func(c *gin.Context) { ErrCode(c, "agent.not_found", nil, "agent not found", "") }, http.StatusBadRequest, "agent.not_found"},
		{"business error with data", func(c *gin.Context) {
			ErrCodeData(c, "agent.name_taken", nil, "name taken", map[string]any{"suggested_name": "x"}, "")
		}, http.StatusBadRequest, "agent.name_taken"},
		{"quota", func(c *gin.Context) {
			ErrQuotaCode(c, "quota.session_storage_exceeded", nil, "storage full", nil, "")
		}, http.StatusInsufficientStorage, "quota.session_storage_exceeded"},
	}

	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			c, rec := newCtx()
			tc.emit(c)

			if rec.Code != tc.status {
				t.Fatalf("HTTP status = %d, want %d", rec.Code, tc.status)
			}
			body := decode(t, rec)
			if got, _ := body["error"].(string); got != tc.code {
				t.Fatalf("body.error = %q, want %q", got, tc.code)
			}
			// The integer repeated the status; keeping it would give one fact two identities, and a client
			// that read it could not tell a business failure from a transport one on a stale code.
			if _, ok := body["code"]; ok {
				t.Fatal("the business envelope must not carry body.code")
			}
			if _, ok := body["data"]; !ok {
				t.Fatal("the business envelope must always carry data (null when there is none)")
			}
		})
	}
}

// The transport envelope is deliberately different: a real status, a reason enum in `reason`, and no `error`
// field — that name belongs to the business code, so a client reading either envelope can never confuse them.
func TestTransportEnvelopeKeepsItsOwnShape(t *testing.T) {
	c, rec := newCtx()
	SendErrorResponse(c, http.StatusConflict, "conflict", "schema taken")

	if rec.Code != http.StatusConflict {
		t.Fatalf("HTTP status = %d, want %d", rec.Code, http.StatusConflict)
	}
	body := decode(t, rec)
	if body["reason"] != "conflict" {
		t.Fatalf("reason = %v, want conflict", body["reason"])
	}
	if body["message"] != "schema taken" {
		t.Fatalf("message = %v, want the diagnostic text", body["message"])
	}
	if _, ok := body["error"]; ok {
		t.Fatal("the transport envelope must not carry a business code")
	}
	if _, ok := body["code"]; ok {
		t.Fatal("the transport envelope must not carry body.code")
	}
}

// msg is the operator's sentence, not the user's: it is left out unless XHTTP_DIAGNOSTICS asked for it, so
// no frontend can regress into showing English diagnostics.
func TestMsgIsDiagnosticOnly(t *testing.T) {
	old := diagnostics
	t.Cleanup(func() { diagnostics = old })

	diagnostics = false
	c, rec := newCtx()
	ErrCode(c, "agent.not_found", nil, "agent not found", "")
	if _, ok := decode(t, rec)["msg"]; ok {
		t.Fatal("msg must be absent unless XHTTP_DIAGNOSTICS is set")
	}

	diagnostics = true
	c, rec = newCtx()
	ErrCode(c, "agent.not_found", nil, "agent not found", "")
	if got := decode(t, rec)["msg"]; got != "agent not found" {
		t.Fatalf("msg = %v, want the diagnostic text", got)
	}
}

// An empty trace falls back to Host+Path: while debugging you have to be able to tell which instance a
// path landed on.
func TestEmptyTraceFallsBackToHostAndPath(t *testing.T) {
	c, rec := newCtx()
	OkJSON(c, "ok", nil, "")

	trace, _ := decode(t, rec)["trace"].(string)
	if trace != "example.com/probe" {
		t.Fatalf("trace = %q, want example.com/probe", trace)
	}
}
