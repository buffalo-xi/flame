// Package xhttp is the single HTTP response envelope for nexus.
//
// Two envelopes coexist and the boundary between them must hold:
//   - business results → {data, trace} on success, {error, params, data, trace} on failure. The HTTP status
//     carries the outcome (200 / 400 / 507), so an intermediary that only reads the status — a proxy log, an
//     APM rule, `curl -f` — can tell a failed call from a successful one. A client tells the two apart by the
//     presence of `error`; the integer that used to repeat the status is gone.
//   - transport / routing errors (401 / 403 / 409 / 503) → {reason, message} at a real status, emitted by
//     SendErrorResponse. `reason` is a one-segment enum and can never be mistaken for a business code
//     (`error`, two segments) — the two grammars used to share one field name, which is what made the old
//     envelope ambiguous.
//
// `msg` is an English diagnostic for logs and curl, never user-facing copy: what a user reads is the business
// code plus a locale bundle (nexus/docs/error-codes.md). It is therefore sent only when the instance is asked
// to be verbose — start it with XHTTP_DIAGNOSTICS=1 to read the reason in curl.
//
// Do not invent a third form. Writing c.JSON directly is only allowed for health / readiness probes that need
// bare JSON plus a real status code (see nexus/cmd/router.go).
package xhttp

import (
	"net/http"
	"os"

	"github.com/gin-gonic/gin"
)

// Business outcomes. They are kept only to decide the HTTP status: the number is no longer written into the
// body, because it repeated the status and 507 — Insufficient Storage — is a status of its own.
const (
	codeOK      = 200 // success
	codeInvalid = 400 // invalid arguments / business failure
	codeQuota   = 507 // quota exhausted (storage or session count)
)

// diagnostics adds the English `msg` to every envelope; see the package comment.
var diagnostics = os.Getenv("XHTTP_DIAGNOSTICS") != ""

// statusOf maps a business outcome onto the HTTP status that carries it.
//
// The status is the one place the outcome appears: a gateway, an APM or `curl -f` sees only the status, and
// 507 is a real status code — Insufficient Storage — which is why the quota envelope never fitted an
// "always 200" model.
func statusOf(code int) int {
	switch code {
	case codeOK:
		return http.StatusOK
	case codeQuota:
		return http.StatusInsufficientStorage
	default:
		return http.StatusBadRequest
	}
}

// envelopeBody builds one business envelope. A success is {data, trace}; a failure adds `error` and `params`,
// and that presence — not a numeric code — is what a client keys on.
//
// An empty trace falls back to Host+Path: while debugging you must be able to tell which instance a given
// path landed on.
func envelopeBody(c *gin.Context, msg string, data interface{}, trace string) gin.H {
	if trace == "" {
		trace = c.Request.Host + c.Request.URL.Path
	}
	body := gin.H{
		"data":  data,
		"trace": trace,
	}
	if diagnostics && msg != "" {
		body["msg"] = msg
	}
	return body
}

// respond writes a success envelope.
func respond(c *gin.Context, code int, msg string, data interface{}, trace string) {
	c.JSON(statusOf(code), envelopeBody(c, msg, data, trace))
}

// fail writes a business failure: {error, params, data, trace}.
func fail(c *gin.Context, code int, errCode string, params map[string]any, msg string, data interface{}, trace string) {
	body := envelopeBody(c, msg, data, trace)
	body["error"] = errCode
	body["params"] = params
	c.JSON(statusOf(code), body)
}

// OkJSON returns the success envelope (HTTP 200).
// msg: diagnostic text, sent only with XHTTP_DIAGNOSTICS
// data: response payload
// trace: caller path, defaulting to Host+Path
func OkJSON(c *gin.Context, msg string, data interface{}, trace string) {
	respond(c, codeOK, msg, data, trace)
}

// ErrQuotaCode reports an exhausted quota (HTTP 507) plus a machine-readable code.
//
// It differs from a plain argument error by the status: the frontend uses 507 to tell "storage / sessions
// full" apart from "you typed something wrong" and can offer guidance such as "go clean up" instead of just
// a red bar. The code distinguishes the two 507 cases (session storage full, session count full), because the
// frontend picks its copy by `error` rather than guessing from the status.
//
// data should carry locator information: {"scope":"session","metric":"bytes","used":..,"limit":..}, and
// "evicted" (the files the pre-check already deleted) when there are any.
func ErrQuotaCode(c *gin.Context, errCode string, params map[string]any, msg string, data interface{}, trace string) {
	fail(c, codeQuota, errCode, params, msg, data, trace)
}

// ErrCode is a business error plus a machine-readable code (HTTP 400; the frontend translates it, see
// nexus/docs/error-codes.md).
//
// The code is what the frontend renders: `error` names the sentence, `params` supplies its values, and the
// backend does not care about language. msg is the English diagnostic for logs and curl — with
// XHTTP_DIAGNOSTICS=1 it is also sent in the body, but no client may render it.
//
// The parameter is named params rather than reusing data: in this envelope data means "payload for the other
// side", while this is "copy variables" (name, count, limit) and mixing them would mislead the frontend.
// params carries displayable scalars only — never internal addresses, SQL or stack traces.
func ErrCode(c *gin.Context, errCode string, params map[string]any, msg string, trace string) {
	fail(c, codeInvalid, errCode, params, msg, nil, trace)
}

// ErrCodeData is a business error plus a machine-readable code and attached data (HTTP 400).
//
// It differs from ErrCode only in data: some errors carry structured information besides the copy (for
// example a name clash's suggested_name / can_overwrite, which turns the red bar into a "confirm overwrite"
// button). Those responses cannot use plain ErrCode, or data collapses to null and the UI degrades to
// "rename only".
func ErrCodeData(c *gin.Context, errCode string, params map[string]any, msg string, data interface{}, trace string) {
	fail(c, codeInvalid, errCode, params, msg, data, trace)
}

// SendErrorResponse returns a transport / routing error (for front-gate failures).
//
// Unlike the business envelopes above, the body is {reason, message} at a real status: `reason` is a
// snake_case enum (invalid_request / not_found / unauthorized / forbidden / conflict / rate_limited /
// internal_error) and is deliberately not called `error` — that name belongs to the business code, and two
// grammars under one field is exactly what used to make a transport 404 look like a business failure.
func SendErrorResponse(c *gin.Context, status int, reason, message string) {
	c.JSON(status, gin.H{"reason": reason, "message": message})
}
