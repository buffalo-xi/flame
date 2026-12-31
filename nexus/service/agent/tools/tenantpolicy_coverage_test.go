package tools

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"
)

// gateFuncs are the call-time tenant-switch checks. A tool that (directly or through a helper) calls one of them refuses
// the write when the tenant switched that class off, so it must be mapped in TenantPolicyOf: otherwise the resolver hands
// the tool to the model and the refusal only lands after the model already tried - the "no path around the tenant policy"
// rule, enforced mechanically instead of by a comment.
var gateFuncs = map[string]bool{
	"requirePublish":           true,
	"requireVersionWrite":      true,
	"requireEndpointWrite":     true,
	"requireEndpointExpose":    true,
	"writeGlobalVarsAllowed":   true,
	"manageConnectionsAllowed": true,
	"requireManageConnections": true,
}

// TestTenantPolicyMappingMatchesCallSites pins the mapping to the tools that actually enforce a switch.
//
// Both directions matter and both are silent when wrong:
//   - a gated tool missing from the mapping is injected anyway (the model sees it, the call is refused);
//   - a mapped tool without a gate is dropped from the run although nothing would have refused it.
//
// The two sets are derived from the package's own source, so a new write tool cannot join one side alone.
func TestTenantPolicyMappingMatchesCallSites(t *testing.T) {
	fset := token.NewFileSet()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatalf("read package dir: %v", err)
	}

	// decls: "func f" or "Type.Method" -> called local identifiers; metas: type -> Meta decl.
	decls := map[string][]string{}
	metas := map[string]*ast.FuncDecl{}
	var files []*ast.File
	for _, e := range entries {
		name := e.Name()
		if e.IsDir() || !strings.HasSuffix(name, ".go") || strings.HasSuffix(name, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, name, nil, 0)
		if err != nil {
			t.Fatalf("parse %s: %v", name, err)
		}
		files = append(files, f)
	}

	for _, f := range files {
		for _, d := range f.Decls {
			fd, ok := d.(*ast.FuncDecl)
			if !ok || fd.Body == nil {
				continue
			}
			key := fd.Name.Name
			recv := receiverType(fd)
			if recv != "" {
				key = recv + "." + fd.Name.Name
				if fd.Name.Name == "Meta" {
					metas[recv] = fd
				}
			}
			decls[key] = calledIdents(fd.Body)
		}
	}

	// Fixpoint: a decl is gated when it calls a gate function or a gated decl.
	gated := map[string]bool{}
	for key, calls := range decls {
		for _, c := range calls {
			if gateFuncs[c] {
				gated[key] = true
				break
			}
		}
	}
	for changed := true; changed; {
		changed = false
		for key, calls := range decls {
			if gated[key] {
				continue
			}
			for _, c := range calls {
				if gated[c] {
					gated[key] = true
					changed = true
					break
				}
			}
		}
	}

	// Tools with a gated method, mapped to their model-facing name.
	registry := map[string]bool{}
	for _, tool := range List() {
		registry[tool.Meta().Name] = true
	}
	gotGate := map[string]bool{}
	for key := range gated {
		typ, _, ok := strings.Cut(key, ".")
		if !ok {
			continue // a plain function, not a tool method
		}
		meta := metas[typ]
		if meta == nil {
			t.Fatalf("%s enforces a tenant switch but declares no Meta(): cannot tell which tool it is", typ)
		}
		name := metaName(meta)
		if name == "" {
			t.Fatalf("%s: Meta() does not name the tool in a ToolMeta literal", typ)
		}
		if !registry[name] {
			t.Errorf("%s: Meta() names %q, which is not registered", typ, name)
		}
		gotGate[name] = true
	}

	gotMapped := map[string]bool{}
	for name := range registry {
		if TenantPolicyOf(name) != "" {
			gotMapped[name] = true
		}
	}

	for name := range gotGate {
		if !gotMapped[name] {
			t.Errorf("%q enforces a tenant switch but TenantPolicyOf returns \"\": add it to tenantpolicy.go, "+
				"otherwise it is injected even though the tenant switched the class off", name)
		}
	}
	for name := range gotMapped {
		if !gotGate[name] {
			t.Errorf("%q is mapped to a tenant switch but never enforces one: it would be dropped from the run "+
				"although nothing would have refused it", name)
		}
	}
	if len(gotGate) == 0 {
		t.Fatal("no gated tool found: the scan is broken, not the mapping")
	}
}

// receiverType returns the receiver's type name ("" for a plain function / an anonymous receiver).
func receiverType(fd *ast.FuncDecl) string {
	if fd.Recv == nil || len(fd.Recv.List) == 0 {
		return ""
	}
	t := fd.Recv.List[0].Type
	if star, ok := t.(*ast.StarExpr); ok {
		t = star.X
	}
	if id, ok := t.(*ast.Ident); ok {
		return id.Name
	}
	return ""
}

// calledIdents lists the bare function names called in a body (tenant gate helpers are package-level functions).
func calledIdents(body *ast.BlockStmt) []string {
	var out []string
	ast.Inspect(body, func(n ast.Node) bool {
		call, ok := n.(*ast.CallExpr)
		if !ok {
			return true
		}
		if id, ok := call.Fun.(*ast.Ident); ok {
			out = append(out, id.Name)
		}
		return true
	})
	return out
}

// metaName reads the tool name out of a Meta() body: the first `Name: "..."` of a ToolMeta literal.
func metaName(fd *ast.FuncDecl) string {
	var name string
	ast.Inspect(fd.Body, func(n ast.Node) bool {
		lit, ok := n.(*ast.CompositeLit)
		if !ok || name != "" {
			return name == ""
		}
		if id, ok := lit.Type.(*ast.Ident); !ok || id.Name != "ToolMeta" {
			return true
		}
		for _, el := range lit.Elts {
			kv, ok := el.(*ast.KeyValueExpr)
			if !ok {
				continue
			}
			if key, ok := kv.Key.(*ast.Ident); !ok || key.Name != "Name" {
				continue
			}
			if v, ok := kv.Value.(*ast.BasicLit); ok && v.Kind == token.STRING {
				if s, err := strconv.Unquote(v.Value); err == nil {
					name = s
				}
			}
		}
		return false
	})
	return name
}
