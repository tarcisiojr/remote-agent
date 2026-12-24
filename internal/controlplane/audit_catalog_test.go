package controlplane_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"maps"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"

	cp "remote-agents/internal/controlplane"
)

// composedActions são as ações montadas em pedaços, que a leitura do código não junta.
var composedActions = map[string][]string{
	`actions(srv.Level) + verb`: {
		"mcp.create", "mcp.update", "mcp.delete", "mcp.changed", "mcp.issuer", "mcp.login_connect", "mcp.login_disconnect", "mcp.login_failed", "mcp.login_tasks",
		"mcp.personal_create", "mcp.personal_update", "mcp.personal_delete", "mcp.personal_changed", "mcp.personal_issuer",
		"mcp.personal_login_connect", "mcp.personal_login_disconnect", "mcp.personal_login_failed", "mcp.personal_login_tasks",
	},
	`actions(a.server.Level) + "use"`: {"mcp.use", "mcp.personal_use"},
	`s.auditName("create")`:           {"connection.create", "team.connection_create"},
	`s.auditName("update")`:           {"connection.update", "team.connection_update"},
	`s.auditName("delete")`:           {"connection.delete", "team.connection_delete"},
	`"secret." + verb`:                {"secret.put", "secret.delete"},
	`"team.variable_" + verb`:         {"team.variable_put", "team.variable_delete"},
	"prefix + action": {
		"profile.create", "profile.update", "profile.restore", "profile.state", "profile.delete",
		"profile.personal_create", "profile.personal_update", "profile.personal_restore", "profile.personal_state", "profile.personal_delete",
	},
}

// auditedCode procura no código as ações que ele registra.
type auditedCode struct {
	t     *testing.T
	fset  *token.FileSet
	files []*ast.File
	found map[string]string // a ação e onde ela aparece
	seen  map[string]bool
}

// Toda ação registrada tem uma categoria: ou o detalhe dela é aberto, e sai da
// plataforma, ou é fechado. O prazo é um só, o da auditoria.
func TestTodaAcaoDaAuditoriaTemCategoria(t *testing.T) {
	c := auditedCode{t: t, fset: token.NewFileSet(), found: map[string]string{}, seen: map[string]bool{}}
	err := filepath.WalkDir(".", func(path string, d fs.DirEntry, err error) error {
		if err != nil || d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return err
		}
		if dir := filepath.Dir(path); dir == "storetest" || dir == "cptest" {
			return nil
		}
		f, err := parser.ParseFile(c.fset, path, nil, 0)
		c.files = append(c.files, f)
		return err
	})
	if err != nil {
		t.Fatal(err)
	}
	c.calls("Audit", 5, 2)
	c.calls("NewAudit", 4, 1)
	if len(c.found) < 150 {
		t.Fatalf("a leitura do código achou só %d ações", len(c.found))
	}
	open, closed := cp.AuditCatalog()
	for _, action := range slices.Sorted(maps.Keys(c.found)) {
		if n := count(open, action) + count(closed, action); n != 1 {
			t.Errorf("%s (%s) está em %d categorias: ponha em openDetails, se o detalhe pode sair da plataforma, ou em closedDetails", action, c.found[action], n)
		}
	}
	for _, action := range slices.Concat(open, closed) {
		if c.found[action] == "" {
			t.Errorf("%s está no catálogo, e ninguém a registra", action)
		}
	}
}

func count(list []string, s string) int {
	return len(slices.DeleteFunc(slices.Clone(list), func(v string) bool { return v != s }))
}

// calls lê o argumento arg de toda chamada a name com args argumentos.
func (c *auditedCode) calls(name string, args, arg int) {
	key := name + "/" + strconv.Itoa(arg)
	if c.seen[key] {
		return
	}
	c.seen[key] = true
	for _, f := range c.files {
		for _, d := range f.Decls {
			ast.Inspect(d, func(n ast.Node) bool {
				call, ok := n.(*ast.CallExpr)
				if !ok || len(call.Args) != args {
					return true
				}
				switch fun := call.Fun.(type) {
				case *ast.Ident:
					ok = fun.Name == name
				case *ast.SelectorExpr:
					ok = fun.Sel.Name == name
				default:
					ok = false
				}
				if ok {
					c.resolve(d, call.Args[arg])
				}
				return true
			})
		}
	}
}

// resolve acha os textos que a expressão pode ter: ela mesma, uma constante, o que a
// função põe na variável ou o que quem chama a função passa.
func (c *auditedCode) resolve(in ast.Decl, e ast.Expr) {
	where := c.fset.Position(e.Pos()).String()
	switch e := e.(type) {
	case *ast.BasicLit:
		if action, err := strconv.Unquote(e.Value); err == nil && action != "" {
			c.found[action] = where
		}
		return
	case *ast.SelectorExpr:
		if c.assigned(e.Sel.Name) {
			return
		}
	case *ast.Ident:
		if fn, ok := in.(*ast.FuncDecl); ok {
			i, total, at := 0, 0, -1
			for _, field := range fn.Type.Params.List {
				for _, name := range field.Names {
					if name.Name == e.Name {
						at = i
					}
					i++
				}
				total = i
			}
			if at >= 0 {
				c.calls(fn.Name.Name, total, at)
				return
			}
		}
		if c.local(in, e.Name) || c.assigned(e.Name) {
			return
		}
	}
	if known, ok := composedActions[c.text(e)]; ok {
		for _, action := range known {
			c.found[action] = where
		}
		return
	}
	c.t.Errorf("%s: não sei que ações %q registra; ponha em composedActions", where, c.text(e))
}

// local lê o que a função atribui à variável.
func (c *auditedCode) local(in ast.Decl, name string) (ok bool) {
	ast.Inspect(in, func(n ast.Node) bool {
		if a, is := n.(*ast.AssignStmt); is && len(a.Lhs) == len(a.Rhs) {
			for i, left := range a.Lhs {
				if v, is := left.(*ast.Ident); is && v.Name == name {
					ok = true
					c.resolve(in, a.Rhs[i])
				}
			}
		}
		return true
	})
	return ok
}

// assigned lê a constante, ou o campo que os cadastros preenchem.
func (c *auditedCode) assigned(name string) (ok bool) {
	for _, f := range c.files {
		ast.Inspect(f, func(n ast.Node) bool {
			switch n := n.(type) {
			case *ast.ValueSpec:
				for i, v := range n.Names {
					if v.Name == name && i < len(n.Values) {
						ok = true
						c.resolve(nil, n.Values[i])
					}
				}
			case *ast.KeyValueExpr:
				if k, is := n.Key.(*ast.Ident); is && k.Name == name {
					ok = true
					c.resolve(nil, n.Value)
				}
			}
			return true
		})
	}
	return ok
}

func (c *auditedCode) text(e ast.Expr) string {
	switch e := e.(type) {
	case *ast.Ident:
		return e.Name
	case *ast.BasicLit:
		return e.Value
	case *ast.SelectorExpr:
		return c.text(e.X) + "." + e.Sel.Name
	case *ast.BinaryExpr:
		return c.text(e.X) + " " + e.Op.String() + " " + c.text(e.Y)
	case *ast.CallExpr:
		args := make([]string, len(e.Args))
		for i, a := range e.Args {
			args[i] = c.text(a)
		}
		return c.text(e.Fun) + "(" + strings.Join(args, ", ") + ")"
	}
	return "?"
}
