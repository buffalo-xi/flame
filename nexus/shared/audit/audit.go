// Package audit records management mutations into platform.audit_logs: middleware covers every
// mutating admin/platform request as a safety net, and handlers of high-risk operations add explicit
// entries with before/after snapshots and a semantic action.
package audit

import (
	"bytes"
	"database/sql"
	"encoding/json"
	"io"
	"net/http"
	"strconv"
	"strings"
	"sync"
	"time"

	"flame/nexus/shared/config"
	"flame/nexus/shared/db"
	"flame/nexus/shared/redact"
	"flame/tools/xlog"

	"github.com/gin-gonic/gin"
	"github.com/google/uuid"
	"github.com/lib/pq"
)

const (
	ActorPlatform = "platform_user"
	ActorTenant   = "tenant_user"
	ActorService  = "service_user"
	ActorSystem   = "system"

	ctxActorKey    = "auditActor"
	ctxRecordedKey = "auditRecorded"
)

// Actor is who performed the action.
type Actor struct {
	Kind   string
	ID     string
	Name   string
	Schema string
}

// Entry is one audit record.
type Entry struct {
	Schema     string
	ActorKind  string
	ActorID    string
	ActorName  string
	Action     string
	TargetType string
	TargetID   string
	TargetName string
	HTTPMethod string
	Path       string
	Status     string
	ErrorCode  string
	Before     any
	After      any
	OccurredAt time.Time
}

// Row is a stored audit record returned by queries.
type Row struct {
	ID         string          `json:"id"`
	OccurredAt time.Time       `json:"occurred_at"`
	Schema     string          `json:"schema"`
	ActorKind  string          `json:"actor_kind"`
	ActorID    string          `json:"actor_id"`
	ActorName  string          `json:"actor_name"`
	Action     string          `json:"action"`
	TargetType string          `json:"target_type"`
	TargetID   string          `json:"target_id"`
	TargetName string          `json:"target_name"`
	HTTPMethod string          `json:"http_method"`
	Path       string          `json:"path"`
	Status     string          `json:"status"`
	ErrorCode  string          `json:"error_code"`
	Before     json.RawMessage `json:"before,omitempty"`
	After      json.RawMessage `json:"after,omitempty"`
}

func table() string {
	return pq.QuoteIdentifier(config.Cfg.Database.PlatformSchema) + ".audit_logs"
}

// ---- async writer ----

var (
	ch   = make(chan *Entry, 512)
	once sync.Once
)

func start() {
	once.Do(func() {
		go func() {
			for e := range ch {
				if err := Insert(e); err != nil {
					xlog.Error("[AUDIT] failed to write audit entry action=%s: %v", e.Action, err)
				}
			}
		}()
	})
}

func enqueue(e *Entry) {
	if e == nil || db.DB == nil {
		return
	}
	start()
	select {
	case ch <- e:
	default:
		xlog.Error("[AUDIT] queue full, dropping audit entry action=%s schema=%s", e.Action, e.Schema)
	}
}

// Insert writes one audit entry synchronously (redacting before/after).
func Insert(e *Entry) error {
	if e.OccurredAt.IsZero() {
		e.OccurredAt = time.Now().UTC()
	}
	if e.Status == "" {
		e.Status = "ok"
	}
	if e.ActorKind == "" {
		e.ActorKind = ActorSystem
	}
	var before, after any
	if e.Before != nil {
		before = redact.Value(e.Before)
	}
	if e.After != nil {
		after = redact.Value(e.After)
	}
	bBytes, _ := json.Marshal(before)
	aBytes, _ := json.Marshal(after)
	var bArg, aArg any
	if before != nil {
		bArg = string(bBytes)
	}
	if after != nil {
		aArg = string(aBytes)
	}
	_, err := db.DB.Exec(`INSERT INTO `+table()+`
		(id, occurred_at, schema_name, actor_kind, actor_id, actor_name, action,
		 target_type, target_id, target_name, http_method, path, status, error_code, before, after)
		VALUES ($1,$2,$3,$4,NULLIF($5,'')::uuid,$6,$7,$8,$9,$10,$11,$12,$13,$14,$15::jsonb,$16::jsonb)`,
		uuid.NewString(), e.OccurredAt, e.Schema, e.ActorKind, e.ActorID, e.ActorName, e.Action,
		e.TargetType, e.TargetID, e.TargetName, e.HTTPMethod, e.Path, e.Status, e.ErrorCode, bArg, aArg)
	return err
}

// Record adds an explicit entry for the current request (before/after snapshots, semantic action).
// It marks the request as recorded so the middleware fallback does not add a generic duplicate.
func Record(c *gin.Context, e Entry) {
	if c == nil {
		return
	}
	if actor, ok := actorFromContext(c); ok {
		if e.Schema == "" {
			e.Schema = actor.Schema
		}
		if e.ActorKind == "" {
			e.ActorKind = actor.Kind
			e.ActorID = actor.ID
			e.ActorName = actor.Name
		}
	}
	if e.HTTPMethod == "" {
		e.HTTPMethod = c.Request.Method
	}
	if e.Path == "" {
		e.Path = c.Request.URL.Path
	}
	c.Set(ctxRecordedKey, true)
	enqueue(&e)
}

func actorFromContext(c *gin.Context) (Actor, bool) {
	v, ok := c.Get(ctxActorKey)
	if !ok {
		return Actor{}, false
	}
	a, ok := v.(Actor)
	return a, ok
}

func isMutating(method string) bool {
	switch method {
	case http.MethodPost, http.MethodPut, http.MethodPatch, http.MethodDelete:
		return true
	}
	return false
}

// Middleware records every mutating request made by an authenticated actor. actorOf extracts the
// actor (returns ok=false for unauthenticated / non-management requests which are not audited).
func Middleware(actorOf func(*gin.Context) (Actor, bool)) gin.HandlerFunc {
	return func(c *gin.Context) {
		if !isMutating(c.Request.Method) {
			c.Next()
			return
		}
		actor, ok := actorOf(c)
		if !ok {
			c.Next()
			return
		}
		// Skip file download tickets / login-like routes (not audit-worthy or not reachable here).
		path := c.Request.URL.Path
		if strings.Contains(path, "/login") || strings.Contains(path, "/gatewaytest") || strings.Contains(path, "/filedl/") {
			c.Next()
			return
		}
		c.Set(ctxActorKey, actor)

		// Capture a bounded, redacted JSON request body as the generic "after" evidence.
		var body any
		ct := c.GetHeader("Content-Type")
		if strings.Contains(ct, "application/json") && c.Request.Body != nil {
			raw, _ := io.ReadAll(io.LimitReader(c.Request.Body, 64*1024))
			c.Request.Body = io.NopCloser(bytes.NewReader(raw))
			if len(bytes.TrimSpace(raw)) > 0 {
				var parsed any
				if json.Unmarshal(raw, &parsed) == nil {
					body = redact.Value(parsed)
				}
			}
		}

		c.Next()

		if v, ok := c.Get(ctxRecordedKey); ok && v == true {
			return
		}
		route := c.FullPath()
		if route == "" {
			route = path
		}
		status := "ok"
		if c.Writer.Status() >= 400 {
			status = "error"
		}
		targetID := ""
		for _, p := range c.Params {
			if p.Key == "id" || p.Key == "name" || p.Key == "schema" {
				targetID = p.Value
				break
			}
		}
		enqueue(&Entry{
			Schema:     actor.Schema,
			ActorKind:  actor.Kind,
			ActorID:    actor.ID,
			ActorName:  actor.Name,
			Action:     "http:" + c.Request.Method + " " + route,
			TargetID:   targetID,
			HTTPMethod: c.Request.Method,
			Path:       path,
			Status:     status,
			After:      body,
		})
	}
}

// ---- queries ----

// Filter narrows audit queries. Schema empty = all (platform view); tenant endpoints force their own.
type Filter struct {
	Schema     string
	From       time.Time
	To         time.Time
	Action     string
	ActorID    string
	TargetType string
	TargetID   string
	Status     string
}

func auditWhere(f Filter, args *[]any) string {
	conds := []string{"true"}
	add := func(cond string, v any) {
		*args = append(*args, v)
		conds = append(conds, strings.ReplaceAll(cond, "?", "$"+itoa(len(*args))))
	}
	if f.Schema != "" {
		add("schema_name = ?", f.Schema)
	}
	if !f.From.IsZero() {
		add("occurred_at >= ?", f.From)
	}
	if !f.To.IsZero() {
		add("occurred_at < ?", f.To)
	}
	if f.Action != "" {
		escaped := strings.NewReplacer("\\", "\\\\", "%", "\\%", "_", "\\_").Replace(f.Action)
		add("action LIKE ?", escaped+"%")
	}
	if f.ActorID != "" {
		add("actor_id = ?::uuid", f.ActorID)
	}
	if f.TargetType != "" {
		add("target_type = ?", f.TargetType)
	}
	if f.TargetID != "" {
		add("target_id = ?", f.TargetID)
	}
	if f.Status != "" {
		add("status = ?", f.Status)
	}
	return strings.Join(conds, " AND ")
}

func itoa(i int) string { return strconv.Itoa(i) }

// List returns audit rows (without before/after payloads) and the total count.
func List(f Filter, limit, offset int) ([]Row, int64, error) {
	var args []any
	cond := auditWhere(f, &args)
	var total int64
	if err := db.DB.QueryRow(`SELECT count(*) FROM `+table()+` WHERE `+cond, args...).Scan(&total); err != nil {
		return nil, 0, err
	}
	if limit <= 0 || limit > 200 {
		limit = 50
	}
	if offset < 0 {
		offset = 0
	}
	args = append(args, limit, offset)
	q := `SELECT id::text, occurred_at, schema_name, actor_kind, COALESCE(actor_id::text,''), actor_name,
	         action, target_type, target_id, target_name, http_method, path, status, error_code
	    FROM ` + table() + ` WHERE ` + cond + ` ORDER BY occurred_at DESC, id LIMIT $` + itoa(len(args)-1) + ` OFFSET $` + itoa(len(args))
	rows, err := db.DB.Query(q, args...)
	if err != nil {
		return nil, 0, err
	}
	defer rows.Close()
	out := make([]Row, 0, limit)
	for rows.Next() {
		var r Row
		if err := rows.Scan(&r.ID, &r.OccurredAt, &r.Schema, &r.ActorKind, &r.ActorID, &r.ActorName,
			&r.Action, &r.TargetType, &r.TargetID, &r.TargetName, &r.HTTPMethod, &r.Path, &r.Status, &r.ErrorCode); err != nil {
			return nil, 0, err
		}
		out = append(out, r)
	}
	return out, total, rows.Err()
}

// Get returns one audit row including before/after snapshots.
func Get(id, schema string) (*Row, error) {
	q := `SELECT id::text, occurred_at, schema_name, actor_kind, COALESCE(actor_id::text,''), actor_name,
	         action, target_type, target_id, target_name, http_method, path, status, error_code, before, after
	    FROM ` + table() + ` WHERE id = $1`
	args := []any{id}
	if schema != "" {
		q += ` AND schema_name = $2`
		args = append(args, schema)
	}
	var r Row
	var before, after []byte
	err := db.DB.QueryRow(q, args...).Scan(&r.ID, &r.OccurredAt, &r.Schema, &r.ActorKind, &r.ActorID, &r.ActorName,
		&r.Action, &r.TargetType, &r.TargetID, &r.TargetName, &r.HTTPMethod, &r.Path, &r.Status, &r.ErrorCode, &before, &after)
	if err == sql.ErrNoRows {
		return nil, nil
	}
	if err != nil {
		return nil, err
	}
	if len(before) > 0 {
		r.Before = json.RawMessage(before)
	}
	if len(after) > 0 {
		r.After = json.RawMessage(after)
	}
	return &r, nil
}

// ActorOption is a distinct actor seen in the audit log, for filter dropdowns.
type ActorOption struct {
	ID     string `json:"id"`
	Name   string `json:"name"`
	Kind   string `json:"kind"`
	Schema string `json:"schema,omitempty"`
}

// Actors lists distinct actors recorded in the audit log (optionally restricted to one tenant schema).
func Actors(schema string) ([]ActorOption, error) {
	q := `SELECT actor_id::text, COALESCE(MAX(actor_name), ''), actor_kind, schema_name
	        FROM ` + table() + ` WHERE actor_id IS NOT NULL`
	var args []any
	if schema != "" {
		q += ` AND schema_name = $1`
		args = append(args, schema)
	}
	q += ` GROUP BY actor_id, actor_kind, schema_name ORDER BY COALESCE(MAX(actor_name), '') ASC, actor_id ASC LIMIT 500`
	rows, err := db.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make([]ActorOption, 0)
	for rows.Next() {
		var a ActorOption
		if err := rows.Scan(&a.ID, &a.Name, &a.Kind, &a.Schema); err != nil {
			return nil, err
		}
		out = append(out, a)
	}
	return out, rows.Err()
}
