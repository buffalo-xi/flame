package executors

import (
	"bufio"
	"context"
	"encoding/base64"
	"encoding/json"
	"errors"
	"flame/nexus/service/flow/core"
	"fmt"
	"io"
	"mime"
	"net"
	"net/http"
	"net/url"
	"strings"
	"syscall"
	"time"
)

var _ Executor = (*HttpExecutor)(nil)

// maxHTTPResponseBytes caps how much of a response the http node keeps in memory, in both response modes: a
// complete body larger than this fails the node instead of exhausting the process, and an SSE stream whose
// collected event data passes it fails the same way.
const maxHTTPResponseBytes = 50 << 20 // 50 MiB

// sseMaxLineBytes caps one SSE line (one scanner token): a longer line fails the node with other instead of
// being dropped or buffered without limit.
const sseMaxLineBytes = 10 << 20 // 10 MiB

// errHTTPResponseTooLarge is returned by readBodyLimited when the response body passes maxHTTPResponseBytes.
var errHTTPResponseTooLarge = errors.New("response body exceeds the size limit")

// The HTTP node's fixed output variables (written by the executor whether or not there is a handler)
var httpFixedOutputVars = map[string]string{
	"mode":            "string",
	"status":          "number",
	"headers":         "string",
	"body":            "string",
	"sse_events":      "array[object]",
	"stream_finished": "boolean",
}

// httpReservedOutputVars is the set of fixed variables a script may not write (same rule as mcp/rpc/llm).
var httpReservedOutputVars = func() map[string]struct{} {
	m := make(map[string]struct{}, len(httpFixedOutputVars))
	for k := range httpFixedOutputVars {
		m[k] = struct{}{}
	}
	return m
}()

// SSEEvent is the structure of an SSE event
type SSEEvent struct {
	ID    string `json:"id"`
	Event string `json:"event"`
	Data  string `json:"data"`
}

type HttpExecutor struct{}

func (e *HttpExecutor) Execute(node *flow.Node, ctx *flow.ExecContext, processID string, nr *flow.NodeResult) error {
	if node.Data == nil || node.Data.Config == nil {
		return failf(nr, flow.ErrCodeConfig, "node data or config is nil")
	}

	// 1. Parse the http config
	httpCfg, ok := node.Data.Config["http"].(map[string]interface{})
	if !ok {
		return failf(nr, flow.ErrCodeConfig, "http config not found")
	}

	// 2. Initialise the output variables (the fixed ones are topped up: an old node must still have the
	// variables to write even when the config misses them)
	var outputs map[string]interface{}
	if raw, ok := node.Data.Config["outputs"].(map[string]interface{}); ok {
		outputs = raw
	}
	outputs = ensureFixedOutputs(outputs, httpFixedOutputVars)
	nr.InitOutputVars(outputs)
	nr.InitOutputBindings(outputs)

	// 3. Resolve the input variables
	inputArgs, buildErr := resolveInputVars(node, ctx, processID, nr)
	if buildErr != nil {
		return failf(nr, flow.ErrCodeConfig, buildErr.Error())
	}
	tmplCtx := BuildScriptTemplateContext(nr, inputArgs)

	// 4. Build the request
	req, reqErr := buildHTTPRequest(httpCfg, tmplCtx)
	if reqErr != nil {
		return failf(nr, flow.ErrCodeConfig, reqErr.Error())
	}

	// Record the request details (the rendered url/method/headers) into HttpResult
	nr.HttpResult = &flow.HttpResult{
		URL:     req.URL.String(),
		Method:  req.Method,
		Headers: req.Header,
	}

	// 5. Resolve the timeout
	reqTimeout := resolveTimeout(httpCfg)

	// 6. Send the request
	httpCtx := ctx.StdCtx
	if reqTimeout > 0 {
		var cancel context.CancelFunc
		httpCtx, cancel = context.WithTimeout(ctx.StdCtx, time.Duration(reqTimeout)*time.Second)
		defer cancel()
	}

	resp, doErr := doHTTPRequest(httpCtx, req)
	if doErr != nil {
		nodeTimeout := reqTimeout
		if ctx.StdCtx.Err() != nil {
			// The run-level context ended first (run limit or cancellation): blaming the node's own timeout would
			// name the wrong layer.
			nodeTimeout = 0
		}
		return httpRequestError(nr, doErr, nodeTimeout)
	}
	defer resp.Body.Close()

	// 7. Decide the response mode
	mode, modeErr := determineResponseMode(httpCfg, resp)
	if modeErr != nil {
		return failf(nr, flow.ErrCodeConfig, modeErr.Error())
	}

	// Store the mode output variable (written in both response modes, so the handler does not repeat it)
	if err := nr.SetOutputVarWithFire("mode", mode); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write mode: %v", err))
	}

	// Record the response status into HttpResult
	if nr.HttpResult != nil {
		nr.HttpResult.Status = resp.StatusCode
	}

	// 8. Parse the handler config
	handlerScript, handlerLang, handlerTimeout, handlerErr := parseHandler(httpCfg, ctx)
	if handlerErr != nil {
		return failf(nr, flow.ErrCodeConfig, handlerErr.Error())
	}

	// 9. Handle the response by mode
	switch mode {
	case "sse_stream":
		return e.handleSSEStream(resp, node, ctx, processID, nr, inputArgs, handlerScript, handlerLang, handlerTimeout, httpCtx, reqTimeout)
	default: // "complete"
		return e.handleComplete(resp, node, ctx, processID, nr, inputArgs, handlerScript, handlerLang, handlerTimeout, httpCtx, reqTimeout)
	}
}

// handleComplete handles a non-streaming response
func (e *HttpExecutor) handleComplete(
	resp *http.Response,
	node *flow.Node, ctx *flow.ExecContext, processID string,
	nr *flow.NodeResult, inputArgs map[string]interface{},
	handlerScript, handlerLang string, handlerTimeout int,
	reqCtx context.Context, reqTimeout int,
) error {
	// Read the whole body, bounded so a huge response cannot exhaust the process
	bodyBytes, err := readBodyLimited(resp.Body)
	if err != nil {
		if errors.Is(err, errHTTPResponseTooLarge) {
			return failf(nr, flow.ErrCodeOther, fmt.Sprintf("response body exceeds %d bytes", maxHTTPResponseBytes))
		}
		return httpReadError(nr, ctx, reqCtx, err, reqTimeout, "failed to read the response body")
	}

	bodyStr := bodyToString(bodyBytes, resp.Header.Get("Content-Type"))

	// Serialise the headers
	headersJSON, _ := json.Marshal(resp.Header)
	headersStr := string(headersJSON)

	// 1. The fixed output variables are always written by the executor (handler or not); mode was already
	// written in Execute
	if err := nr.SetOutputVarWithFire("status", float64(resp.StatusCode)); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write status: %v", err))
	}
	if err := nr.SetOutputVarWithFire("headers", headersStr); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write headers: %v", err))
	}
	if err := nr.SetOutputVarWithFire("body", bodyStr); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write body: %v", err))
	}
	if err := nr.SetOutputVarWithFire("stream_finished", true); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write stream_finished: %v", err))
	}

	// 2. Optional script post-processing: returning a fixed variable is caught and logged, the script only
	// writes custom variables
	if handlerScript != "" {
		eventData := map[string]interface{}{
			"mode":    "complete",
			"status":  float64(resp.StatusCode),
			"headers": resp.Header,
			"body":    bodyStr,
			"done":    true,
		}
		scriptInput := mergeInputs(nr, inputArgs, eventData)
		if err := e.executeHandlerScript(ctx, nr, handlerLang, handlerScript, scriptInput, handlerTimeout); err != nil {
			nr.Finish(flow.StatusFailed, err.ErrCode, err.ErrMsg)
			return err
		}
	}

	// 3. A 4xx/5xx is a failure, decided after the handler ran: the fixed variables are already written, so an on_error
	// handler still sees status / headers / body, and the handler can lift an error payload into custom variables. Before
	// this every response was a success, and the only way to act on a 404 was to branch on status downstream.
	if err := failOnStatus(nr, resp.StatusCode, bodyStr); err != nil {
		return err
	}

	nr.Finish(flow.StatusSuccess, "", "")
	return nil
}

// handleSSEStream handles a streamed SSE response
func (e *HttpExecutor) handleSSEStream(
	resp *http.Response,
	node *flow.Node, ctx *flow.ExecContext, processID string,
	nr *flow.NodeResult, inputArgs map[string]interface{},
	handlerScript, handlerLang string, handlerTimeout int,
	reqCtx context.Context, reqTimeout int,
) error {
	// The response metadata is written by the executor; mode was already written in Execute, so it is not
	// repeated here
	headersJSON, _ := json.Marshal(resp.Header)
	if err := nr.SetOutputVarWithFire("status", float64(resp.StatusCode)); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write status: %v", err))
	}
	if err := nr.SetOutputVarWithFire("headers", string(headersJSON)); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write headers: %v", err))
	}

	scanner := bufio.NewScanner(resp.Body)
	// A larger buffer to support long data lines
	scanner.Buffer(make([]byte, 0, 64*1024), sseMaxLineBytes)

	var currentEvent SSEEvent
	eventCount := 0
	// Events are collected unconditionally: with or without a handler, downstream gets the complete
	// sse_events
	var collectedEvents []map[string]interface{}
	collectedBytes := 0

	// runEventHandler is the per-frame script post-processing (custom variables only)
	runEventHandler := func(ev SSEEvent) error {
		if handlerScript == "" {
			return nil
		}
		eventData := map[string]interface{}{
			"mode":  "sse_stream",
			"event": ev.toMap(),
		}
		scriptInput := mergeInputs(nr, inputArgs, eventData)
		if err := e.executeHandlerScript(ctx, nr, handlerLang, handlerScript, scriptInput, handlerTimeout); err != nil {
			nr.Finish(flow.StatusFailed, err.ErrCode, err.ErrMsg)
			return err
		}
		return nil
	}

	// collectEvent appends a finished frame, bounded by maxHTTPResponseBytes so a long stream cannot grow
	// without limit.
	collectEvent := func(ev SSEEvent) error {
		collectedBytes += len(ev.ID) + len(ev.Event) + len(ev.Data)
		if collectedBytes > maxHTTPResponseBytes {
			return failf(nr, flow.ErrCodeOther, fmt.Sprintf("SSE response exceeds %d bytes", maxHTTPResponseBytes))
		}
		eventCount++
		collectedEvents = append(collectedEvents, ev.toMap())
		return runEventHandler(ev)
	}

	for scanner.Scan() {
		line := scanner.Text()

		// An empty line marks the end of an event
		if line == "" {
			if currentEvent.Data != "" || currentEvent.Event != "" {
				if err := collectEvent(currentEvent); err != nil {
					return err
				}
			}
			currentEvent = SSEEvent{}
			continue
		}

		// Parse an SSE line
		if strings.HasPrefix(line, "data:") {
			data := strings.TrimPrefix(line, "data:")
			data = trimLeadingSpace(data)
			if currentEvent.Data != "" {
				currentEvent.Data += "\n" + data
			} else {
				currentEvent.Data = data
			}
		} else if strings.HasPrefix(line, "event:") {
			currentEvent.Event = strings.TrimSpace(strings.TrimPrefix(line, "event:"))
		} else if strings.HasPrefix(line, "id:") {
			currentEvent.ID = strings.TrimSpace(strings.TrimPrefix(line, "id:"))
		}
		// Comment lines (starting with :) and other lines are ignored
	}

	// Handle the last event (when the stream does not end with a blank line)
	if currentEvent.Data != "" || currentEvent.Event != "" {
		if err := collectEvent(currentEvent); err != nil {
			return err
		}
	}

	// A scan error
	if err := scanner.Err(); err != nil {
		if errors.Is(err, bufio.ErrTooLong) {
			return failf(nr, flow.ErrCodeOther, fmt.Sprintf("SSE line exceeds %d bytes", sseMaxLineBytes))
		}
		return httpReadError(nr, ctx, reqCtx, err, reqTimeout, "SSE read error")
	}

	// Not a single data frame arrived (forced sse_stream, or auto-detected from the Content-Type) -> an error
	if eventCount == 0 {
		return failf(nr, flow.ErrCodeConfig, "no SSE data frame arrived in the text/event-stream response")
	}

	if err := nr.SetOutputVar("sse_events", collectedEvents); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write sse_events: %v", err))
	}

	if handlerScript != "" {
		// One extra finishing call when the stream closes
		eventData := map[string]interface{}{
			"mode":        "sse_stream",
			"done":        true,
			"event_count": float64(eventCount),
		}
		scriptInput := mergeInputs(nr, inputArgs, eventData)
		if err := e.executeHandlerScript(ctx, nr, handlerLang, handlerScript, scriptInput, handlerTimeout); err != nil {
			nr.Finish(flow.StatusFailed, err.ErrCode, err.ErrMsg)
			return err
		}
	}

	if err := nr.SetOutputVarWithFire("stream_finished", true); err != nil {
		return failf(nr, flow.ErrCodeVar, fmt.Sprintf("failed to write stream_finished: %v", err))
	}
	// The stream was consumed before this point, so sse_events / stream_finished are already there for on_error.
	if err := failOnStatus(nr, resp.StatusCode, ""); err != nil {
		return err
	}
	nr.Finish(flow.StatusSuccess, "", "")
	return nil
}

// executeHandlerScript runs the handler script and handles its result
func (e *HttpExecutor) executeHandlerScript(
	ctx *flow.ExecContext, nr *flow.NodeResult,
	lang, script string, inputs map[string]interface{}, timeout int,
) *scriptExecError {
	scriptResult, err := ExecuteScript(ctx.StdCtx, lang, script, inputs, nr, timeout)
	if err != nil {
		return &scriptExecError{
			ErrCode: scriptErrCode(err),
			ErrMsg:  fmt.Sprintf("failed to run the handler script: %v", err),
		}
	}

	// A per-frame call: a returned string field is appended and a non-string field overwritten; the fixed
	// variables (mode/status/headers/body/sse_events/stream_finished) are off-limits to the script.
	if scriptResult != nil {
		if err := applyHandlerAppend(nr, scriptResult, httpReservedOutputVars); err != nil {
			return &scriptExecError{
				ErrCode: flow.ErrCodeVar,
				ErrMsg:  fmt.Sprintf("failed to write the handler script result: %v", err),
			}
		}
	}
	return nil
}

type scriptExecError struct {
	ErrCode string
	ErrMsg  string
}

func (e *scriptExecError) Error() string {
	return e.ErrMsg
}

func (e *HttpExecutor) Capabilities() NodeCapabilities {
	return NodeCapabilities{
		ErrorCodes: []string{
			flow.ErrCodeConfig,
			flow.ErrCodeConnection,
			flow.ErrCodeTimeout,
			flow.ErrCodeAuth,
			flow.ErrCodeNotFound,
			flow.ErrCodeScript,
			flow.ErrCodeBusy,
			flow.ErrCodeVar,
			flow.ErrCodeOther,
		},
		Actions:      []flow.ErrorAction{flow.ErrorActionRetry, flow.ErrorActionSkip, flow.ErrorActionHandler},
		HasPost:      true,
		FixedOutputs: outputNames(httpFixedOutputVars),
	}
}

func NewHttpExecutor() *HttpExecutor {
	return &HttpExecutor{}
}

func init() {
	RegisterExecutor("http", NewHttpExecutor())
}

// resolveInputVars resolves the input variables in config.inputs and writes them into nr.InputVars
func resolveInputVars(node *flow.Node, ctx *flow.ExecContext, processID string, nr *flow.NodeResult) (map[string]interface{}, error) {
	cfg := node.Data.Config
	inputs, exist := cfg["inputs"].(map[string]interface{})
	if !exist {
		empty := make(map[string]interface{})
		nr.SetInputVars(empty)
		return empty, nil
	}
	vars, err := ctx.GetVariables(inputs, processID)
	if err != nil {
		return nil, err
	}
	nr.SetInputVars(vars)
	return vars, nil
}

// buildHTTPRequest builds the HTTP request
func buildHTTPRequest(httpCfg map[string]interface{}, tmplCtx map[string]interface{}) (*http.Request, error) {
	// URL
	rawURL, _ := httpCfg["url"].(string)
	if rawURL == "" {
		return nil, fmt.Errorf("url is required")
	}
	renderedURL, err := RenderTemplate(rawURL, tmplCtx)
	if err != nil {
		return nil, fmt.Errorf("failed to render the url template: %w", err)
	}

	// Parse the url and append the query params
	parsedURL, err := url.Parse(strings.TrimSpace(renderedURL))
	if err != nil {
		return nil, fmt.Errorf("failed to parse the url: %w", err)
	}

	params, err := parseKeyValuePairs(httpCfg, "params", tmplCtx)
	if err != nil {
		return nil, err
	}
	if len(params) > 0 {
		q := parsedURL.Query()
		for _, p := range params {
			q.Add(p.Key, p.Value)
		}
		parsedURL.RawQuery = q.Encode()
	}

	// Body
	bodyType, _ := httpCfg["body_type"].(string)
	if bodyType == "" {
		bodyType = "json"
	}
	bodyStr, _ := httpCfg["body"].(string)
	// body_fields is the structured form body (the same {key,value} array shape as headers / params). For
	// "form" it wins over the raw body string, which can represent every value except a literal "&" (the pair
	// separator). Flows saved before body_fields existed only have body, and that path keeps working.
	var formFields []KV
	if bodyType == "form" {
		formFields = parseFormFields(httpCfg)
	}
	hasBody := bodyStr != "" || len(formFields) > 0
	var reqBody io.Reader
	if hasBody {
		renderedBody, err := renderBody(bodyStr, bodyType, formFields, tmplCtx)
		if err != nil {
			return nil, fmt.Errorf("failed to render the body template: %w", err)
		}
		reqBody = strings.NewReader(renderedBody)
	}

	// Method
	method, _ := httpCfg["method"].(string)
	if method == "" {
		method = "GET"
	}

	req, err := http.NewRequest(method, parsedURL.String(), reqBody)
	if err != nil {
		return nil, fmt.Errorf("failed to build the request: %w", err)
	}

	// Headers
	headers, err := parseKeyValuePairs(httpCfg, "headers", tmplCtx)
	if err != nil {
		return nil, err
	}
	for _, h := range headers {
		req.Header.Set(h.Key, h.Value)
	}

	// Set Content-Type from body_type (when it was not set explicitly)
	if hasBody && req.Header.Get("Content-Type") == "" {
		switch bodyType {
		case "json":
			req.Header.Set("Content-Type", "application/json")
		case "form":
			req.Header.Set("Content-Type", "application/x-www-form-urlencoded")
		}
	}

	return req, nil
}

// parseFormFields reads the optional structured form body (http.body_fields). It is only consulted for
// body_type "form"; entries without a key are dropped, the same rule the UI applies when saving.
func parseFormFields(httpCfg map[string]interface{}) []KV {
	raw, ok := httpCfg["body_fields"].([]interface{})
	if !ok {
		return nil
	}
	fields := make([]KV, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		key, _ := m["key"].(string)
		if key == "" {
			continue
		}
		val, _ := m["value"].(string)
		fields = append(fields, KV{Key: key, Value: val})
	}
	return fields
}

// renderBody renders the body template. Every body type except "form" renders the whole body as one template,
// byte for byte. A form body renders each key and value on its own and then form-encodes the rendered result,
// so a template value holding "&", "=" or a space is encoded after substitution instead of breaking the body.
//
// The structured body_fields take precedence when present: they carry the raw key / value pairs, so a literal
// "&" in a value stays part of the value. Without them (flows saved before body_fields existed, or configs
// written by hand) the body is the legacy raw "key=value" pairs joined by "&"; there "&" is the separator
// whatever the author meant.
func renderBody(body, bodyType string, fields []KV, tmplCtx map[string]interface{}) (string, error) {
	if bodyType != "form" {
		return RenderTemplate(body, tmplCtx)
	}
	if len(fields) == 0 {
		for _, pair := range strings.Split(body, "&") {
			if pair == "" {
				continue
			}
			key, val, _ := strings.Cut(pair, "=")
			fields = append(fields, KV{Key: key, Value: val})
		}
	}
	out := make([]string, 0, len(fields))
	for _, f := range fields {
		renderedKey, err := RenderTemplate(f.Key, tmplCtx)
		if err != nil {
			return "", fmt.Errorf("form field %q: %w", f.Key, err)
		}
		renderedVal, err := RenderTemplate(f.Value, tmplCtx)
		if err != nil {
			return "", fmt.Errorf("form field %q: %w", f.Key, err)
		}
		out = append(out, url.QueryEscape(renderedKey)+"="+url.QueryEscape(renderedVal))
	}
	return strings.Join(out, "&"), nil
}

// readBodyLimited reads a response body, failing with errHTTPResponseTooLarge once it passes
// maxHTTPResponseBytes instead of buffering the whole thing.
func readBodyLimited(r io.Reader) ([]byte, error) {
	body, err := io.ReadAll(io.LimitReader(r, maxHTTPResponseBytes+1))
	if err != nil {
		return nil, err
	}
	if len(body) > maxHTTPResponseBytes {
		return nil, errHTTPResponseTooLarge
	}
	return body, nil
}

// KV is a key-value pair
type KV struct {
	Key   string
	Value string
}

// parseKeyValuePairs parses a key-value config such as headers/params. A value template that fails to render
// is an error, the same as url / body: falling back to the raw text would silently send a literal "{{ .input.x }}".
func parseKeyValuePairs(cfg map[string]interface{}, field string, tmplCtx map[string]interface{}) ([]KV, error) {
	raw, ok := cfg[field].([]interface{})
	if !ok {
		return nil, nil
	}
	result := make([]KV, 0, len(raw))
	for _, item := range raw {
		m, ok := item.(map[string]interface{})
		if !ok {
			continue
		}
		key, _ := m["key"].(string)
		val, _ := m["value"].(string)
		if key == "" {
			continue
		}
		renderedVal, err := RenderTemplate(val, tmplCtx)
		if err != nil {
			return nil, fmt.Errorf("failed to render the %s template for %q: %w", field, key, err)
		}
		result = append(result, KV{Key: key, Value: renderedVal})
	}
	return result, nil
}

// httpTransport bounds the dial (name resolution included) so a host that never resolves fails in a few seconds naming
// itself, instead of eating the whole node timeout and reporting a generic "connection" error.
func httpTransport() *http.Transport {
	base, ok := http.DefaultTransport.(*http.Transport)
	if !ok {
		base = &http.Transport{}
	}
	t := base.Clone()
	t.DialContext = httpDialer().DialContext
	return t
}

// httpDialer is the only dialer the http node uses, and it deliberately leaves name resolution to the platform.
//
// It used to install net.Resolver{PreferGo: true} with a 3s dial per lookup, to stop "a dead nameserver eats the whole node
// timeout". That made the opposite happen: the private resolver keeps its own nameserver list and tries them one by one,
// while Dialer.Timeout (which covers resolution) cut the whole attempt at 5s - so on a host whose first nameserver is
// unreachable an 8ms OS lookup became a guaranteed "dial tcp: lookup <host>: i/o timeout", even though curl and every
// other process on the same machine reached the network. The platform resolver already falls back (it resolved the same
// name in 8ms), and Dialer.Timeout still bounds resolution, which is the property the old comment was after.
// The dialer also refuses link-local addresses (169.254.0.0/16 and fe80::/10, including the 169.254.169.254 cloud
// metadata endpoint): the check runs on the resolved address at dial time, so a hostname or a redirect cannot slip
// past it. Private and loopback ranges stay reachable on purpose - calling an internal service is a main use case of
// the http node, and the node is the sanctioned egress path when the sandbox has no net.egress (see
// docs/design-highlights.md, "Known trade-offs").
func httpDialer() *net.Dialer {
	return &net.Dialer{
		Timeout:   5 * time.Second,
		KeepAlive: 30 * time.Second,
		Control: func(network, address string, _ syscall.RawConn) error {
			host, _, err := net.SplitHostPort(address)
			if err != nil {
				return err
			}
			// net.ParseIP rejects a zone suffix (fe80::1%eth0), so strip it first: a scoped address is still
			// link-local, and leaving the zone in would make ParseIP return nil and let it through.
			if i := strings.IndexByte(host, '%'); i >= 0 {
				host = host[:i]
			}
			ip := net.ParseIP(host)
			if ip != nil && (ip.IsLinkLocalUnicast() || ip.IsLinkLocalMulticast()) {
				return fmt.Errorf("link-local address %s is not allowed", ip)
			}
			return nil
		},
	}
}

// httpClient is shared by every run: a client per request drops the connection pool, and a retried node resolves the host
// again. The deadline stays with the request context (see Execute), not with the client.
var httpClient = &http.Client{Transport: httpTransport()}

// doHTTPRequest performs the HTTP request
func doHTTPRequest(ctx context.Context, req *http.Request) (*http.Response, error) {
	return httpClient.Do(req.WithContext(ctx))
}

// httpRequestError turns a transport failure into a node error whose code a retry rule can match.
//
// All three outcomes used to be "connection": a node-level timeout, a name that does not resolve, and a real network
// failure. The timeout case is the one that matters for on_error - retry.codes: ["timeout"] could never match.
func httpRequestError(nr *flow.NodeResult, err error, timeoutSeconds int) error {
	// Name resolution first: a dial that died while resolving also satisfies DeadlineExceeded on some Go versions, and
	// "request timed out after 30s" is the wrong sentence for a lookup that failed in 5s without ever naming the host.
	// net/http wraps both in *url.Error, and errors.As / errors.Is see through the wrappers.
	var dnsErr *net.DNSError
	if errors.As(err, &dnsErr) {
		if dnsErr.IsTimeout {
			return failf(nr, flow.ErrCodeTimeout, fmt.Sprintf("name resolution timed out for %s", dnsErr.Name))
		}
		return failf(nr, flow.ErrCodeConnection, fmt.Sprintf("host not found: %s", dnsErr.Name))
	}
	if errors.Is(err, context.DeadlineExceeded) {
		if timeoutSeconds > 0 {
			return failf(nr, flow.ErrCodeTimeout, fmt.Sprintf("request timed out after %ds", timeoutSeconds))
		}
		return failf(nr, flow.ErrCodeTimeout, "request timed out")
	}
	return failf(nr, flow.ErrCodeConnection, err.Error())
}

// httpReadError classifies a failure while reading the response body or the SSE stream. The node-level timeout
// stays armed until the body is consumed, so a slow body / stream that reaches the deadline reports timeout -
// the same code a timeout before the headers reports - and on_error.retry.codes: ["timeout"] covers both.
func httpReadError(nr *flow.NodeResult, execCtx *flow.ExecContext, reqCtx context.Context, err error, timeoutSeconds int, prefix string) error {
	deadline := errors.Is(err, context.DeadlineExceeded) || (reqCtx != nil && errors.Is(reqCtx.Err(), context.DeadlineExceeded))
	if deadline {
		// A run-level deadline ends the child context too; only name the configured seconds when the run is still
		// live, which means the node's own timeout is what fired.
		if timeoutSeconds > 0 && (execCtx == nil || execCtx.StdCtx == nil || execCtx.StdCtx.Err() == nil) {
			return failf(nr, flow.ErrCodeTimeout, fmt.Sprintf("%s: request timed out after %ds", prefix, timeoutSeconds))
		}
		return failf(nr, flow.ErrCodeTimeout, fmt.Sprintf("%s: request timed out", prefix))
	}
	return failf(nr, flow.ErrCodeConnection, fmt.Sprintf("%s: %v", prefix, err))
}

// determineResponseMode decides the response mode
func determineResponseMode(httpCfg map[string]interface{}, resp *http.Response) (string, error) {
	forced, _ := httpCfg["response_mode"].(string)

	switch forced {
	case "", "complete", "sse_stream":
	default:
		return "", fmt.Errorf("unsupported response_mode: %s (expected complete or sse_stream)", forced)
	}

	// An error response is read as a plain body even when SSE was forced: the payload is the server's explanation (almost
	// always JSON), and parsing it as a stream would report "no SSE data frame" instead of the status that caused it.
	if resp.StatusCode >= http.StatusBadRequest {
		return "complete", nil
	}

	if forced != "" {
		return forced, nil
	}

	// Automatic detection: treat it as SSE only when the Content-Type is text/event-stream
	contentType := resp.Header.Get("Content-Type")
	mediaType, _, _ := mime.ParseMediaType(contentType)
	if mediaType == "text/event-stream" {
		return "sse_stream", nil
	}

	return "complete", nil
}

// bodyToString turns the response body into a string, base64-encoding non-text types
func bodyToString(body []byte, contentType string) string {
	if isTextContent(contentType) {
		return string(body)
	}
	return base64.StdEncoding.EncodeToString(body)
}

// isTextContent reports whether a Content-Type is a text type
func isTextContent(contentType string) bool {
	if contentType == "" {
		return true // treated as text by default
	}
	mediaType, _, _ := mime.ParseMediaType(contentType)
	switch {
	case strings.HasPrefix(mediaType, "text/"):
		return true
	case mediaType == "application/json":
		return true
	case mediaType == "application/xml":
		return true
	case strings.Contains(mediaType, "+json"):
		return true
	case strings.Contains(mediaType, "+xml"):
		return true
	case strings.HasPrefix(mediaType, "application/javascript"):
		return true
	default:
		return false
	}
}

// failOnStatus turns a 4xx/5xx response into a node failure carrying a code on_error can match.
//
// It runs after the body has been read and the fixed variables written, never before: the caller keeps the server's answer
// (status, headers, body) and can act on it from on_error or its handler. Treating every status as a success left "branch
// on status" as the only option and made on_error.retry.codes unable to see an HTTP failure at all.
func failOnStatus(nr *flow.NodeResult, status int, body string) error {
	if status < http.StatusBadRequest {
		return nil
	}
	msg := fmt.Sprintf("HTTP %d %s", status, http.StatusText(status))
	if excerpt := bodyExcerpt(body); excerpt != "" {
		msg += ": " + excerpt
	}
	return failf(nr, statusErrorCode(status), msg)
}

// statusErrorCode maps a status onto the node's vocabulary. auth and not_found are the two with an unambiguous meaning
// (and were already declared by Capabilities but never emitted); the rest collapse into categories on_error can still act
// on rather than one opaque code.
func statusErrorCode(status int) string {
	switch {
	case status == http.StatusUnauthorized || status == http.StatusForbidden:
		return flow.ErrCodeAuth
	case status == http.StatusNotFound:
		return flow.ErrCodeNotFound
	case status == http.StatusRequestTimeout || status == http.StatusGatewayTimeout:
		return flow.ErrCodeTimeout
	case status >= http.StatusInternalServerError:
		return flow.ErrCodeConnection
	default:
		return flow.ErrCodeOther
	}
}

// bodyExcerpt keeps an error message readable: the first 200 runes, newlines flattened.
func bodyExcerpt(body string) string {
	body = strings.TrimSpace(body)
	if body == "" {
		return ""
	}
	if runes := []rune(body); len(runes) > 200 {
		body = string(runes[:200]) + "..."
	}
	return strings.ReplaceAll(body, "\n", " ")
}

// resolveTimeout resolves the request timeout; -1 when not enabled, leaving it to the run context.
func resolveTimeout(httpCfg map[string]interface{}) int {
	return parseTimeoutConfig(httpCfg["timeout"])
}

// parseHandler parses the handler config.
// A handler script only supports lua/python/javascript: template is pure rendering (no side effects, no
// callbacks) and does not fit handler semantics, so it is an explicit error.
func parseHandler(httpCfg map[string]interface{}, ctx *flow.ExecContext) (script, lang string, timeout int, err error) {
	handlerCfg, ok := httpCfg["handler"].(map[string]interface{})
	if !ok {
		return
	}
	script, _ = handlerCfg["script"].(string)
	lang, _ = handlerCfg["lang"].(string)
	if lang == "" {
		lang = "lua"
	}
	if lang == "template" {
		return "", "", 0, fmt.Errorf("the handler does not support the template language")
	}

	timeout = -1
	if tCfg, ok := handlerCfg["timeout"].(map[string]interface{}); ok {
		if enabled, _ := tCfg["enabled"].(bool); enabled {
			if sec, ok := tCfg["seconds"].(float64); ok {
				timeout = int(sec)
			}
		}
	}
	timeout = ctx.ResolveScriptTimeout(lang, timeout)
	return
}

// mergeInputs merges the input args and the event data into the script input
func mergeInputs(nr *flow.NodeResult, inputArgs map[string]interface{}, eventData map[string]interface{}) map[string]interface{} {
	merged := make(map[string]interface{}, len(inputArgs)+len(eventData))
	for k, v := range inputArgs {
		merged[k] = v
	}
	for k, v := range eventData {
		merged[k] = v
	}
	return merged
}

func (ev *SSEEvent) toMap() map[string]interface{} {
	m := make(map[string]interface{})
	if ev.ID != "" {
		m["id"] = ev.ID
	}
	if ev.Event != "" {
		m["event"] = ev.Event
	}
	m["data"] = ev.Data
	return m
}

// trimLeadingSpace removes leading space (at most one)
func trimLeadingSpace(s string) string {
	if len(s) > 0 && s[0] == ' ' {
		return s[1:]
	}
	return s
}
