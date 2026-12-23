// Package testrules confere, nos testes do projeto, os padrões que já os fizeram variar.
// Só entra aqui o que dá para reconhecer sem falso alarme; o resto quem acha é o
// scripts/flaky (docs/development/testes-instaveis.md).
package testrules

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
	"time"
)

// shortest é o menor limite de tempo real que um teste pode cobrar: com a cobertura
// ligada e a máquina ocupada, o que leva milissegundos passa de um segundo.
const shortest = 5 * time.Second

func TestPadroesQueVariam(t *testing.T) {
	files := 0
	for _, root := range []string{"../../internal", "../../cmd"} {
		err := filepath.WalkDir(root, func(path string, _ fs.DirEntry, err error) error {
			if err != nil || !strings.HasSuffix(path, "_test.go") {
				return err
			}
			files++
			set := token.NewFileSet()
			file, err := parser.ParseFile(set, path, nil, parser.SkipObjectResolution)
			if err != nil {
				return err
			}
			for _, problem := range check(set, file) {
				t.Error(problem)
			}
			return nil
		})
		if err != nil {
			t.Fatal(err)
		}
	}
	if files < 100 {
		t.Fatalf("só %d arquivos: o caminho mudou?", files)
	}
}

func check(set *token.FileSet, file *ast.File) (problems []string) {
	for _, decl := range file.Decls {
		if fn, ok := decl.(*ast.FuncDecl); ok && fn.Body != nil {
			for _, n := range lostSends(fn) {
				problems = append(problems, fmt.Sprintf("%s: o aviso se perde se ninguém estiver ouvindo na hora: dê uma vaga ao canal (make(chan T, 1))", set.Position(n.Pos())))
			}
			for _, n := range shortLimits(fn) {
				problems = append(problems, fmt.Sprintf("%s: um limite de tempo real abaixo de %s varia com a carga: use testing/synctest, cobre a ordem do que acontece ou dê folga", set.Position(n.Pos()), shortest))
			}
		}
	}
	return problems
}

// lostSends acha o select com default que envia a um canal que a função criou sem vaga.
func lostSends(fn *ast.FuncDecl) (found []ast.Node) {
	bare := map[string]bool{}
	ast.Inspect(fn, func(n ast.Node) bool {
		if set, ok := n.(*ast.AssignStmt); ok && len(set.Lhs) == len(set.Rhs) {
			for i, value := range set.Rhs {
				name, isName := set.Lhs[i].(*ast.Ident)
				if call, ok := value.(*ast.CallExpr); ok && isName && len(call.Args) == 1 && isIdent(call.Fun, "make") {
					if _, ok := call.Args[0].(*ast.ChanType); ok {
						bare[name.Name] = true
					}
				}
			}
		}
		return true
	})
	ast.Inspect(fn, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectStmt)
		if !ok {
			return true
		}
		clauses := sel.Body.List
		waits := !slices.ContainsFunc(clauses, func(s ast.Stmt) bool { return s.(*ast.CommClause).Comm == nil })
		for _, s := range clauses {
			if send, ok := s.(*ast.CommClause).Comm.(*ast.SendStmt); ok && !waits {
				if name, ok := send.Chan.(*ast.Ident); ok && bare[name.Name] {
					found = append(found, send)
				}
			}
		}
		return true
	})
	return found
}

// shortLimits acha a comparação do tempo real decorrido com um limite escrito e curto.
func shortLimits(fn *ast.FuncDecl) (found []ast.Node) {
	elapsed, fake := map[string]bool{}, false
	ast.Inspect(fn, func(n ast.Node) bool {
		switch n := n.(type) {
		case *ast.SelectorExpr:
			fake = fake || isIdent(n.X, "synctest") // ali o tempo só anda quando ninguém tem o que fazer
		case *ast.AssignStmt:
			if name, ok := n.Lhs[0].(*ast.Ident); ok && len(n.Lhs) == 1 && isSince(n.Rhs[0]) {
				elapsed[name.Name] = true
			}
		}
		return true
	})
	if fake {
		return nil
	}
	ast.Inspect(fn, func(n ast.Node) bool {
		cmp, ok := n.(*ast.BinaryExpr)
		if !ok || cmp.Op != token.GTR && cmp.Op != token.GEQ {
			return true
		}
		name, isName := cmp.X.(*ast.Ident)
		if limit, known := duration(cmp.Y); known && limit < shortest && (isSince(cmp.X) || isName && elapsed[name.Name]) {
			found = append(found, cmp)
		}
		return true
	})
	return found
}

func isIdent(e ast.Expr, name string) bool {
	id, ok := e.(*ast.Ident)
	return ok && id.Name == name
}

func isSince(e ast.Expr) bool {
	call, ok := e.(*ast.CallExpr)
	if !ok {
		return false
	}
	sel, ok := call.Fun.(*ast.SelectorExpr)
	return ok && isIdent(sel.X, "time") && sel.Sel.Name == "Since"
}

// duration lê time.Second e 900*time.Millisecond. O que vem de uma constante com nome não é
// lido: costuma ser o prazo do próprio código.
func duration(e ast.Expr) (time.Duration, bool) {
	switch e := e.(type) {
	case *ast.SelectorExpr:
		unit, ok := map[string]time.Duration{"Microsecond": time.Microsecond, "Millisecond": time.Millisecond, "Second": time.Second, "Minute": time.Minute, "Hour": time.Hour}[e.Sel.Name]
		return unit, ok && isIdent(e.X, "time")
	case *ast.BinaryExpr:
		n, isNumber := e.X.(*ast.BasicLit)
		unit, ok := duration(e.Y)
		if !isNumber || !ok || e.Op != token.MUL {
			return 0, false
		}
		times, err := strconv.Atoi(n.Value)
		return time.Duration(times) * unit, err == nil
	}
	return 0, false
}

func TestReconheceCadaPadrao(t *testing.T) {
	for body, want := range map[string]int{
		// O aviso que se perdia no teste do preview.
		`heard, free := make(chan struct{}), make(chan struct{}); select { case heard <- struct{}{}: default: }; <-free`: 1,
		`heard := make(chan struct{}, 1); select { case heard <- struct{}{}: default: }`:                                 0,
		`heard := make(chan struct{}); select { case heard <- struct{}{}: case <-t.Context().Done(): }`:                  0,
		`select { case s.heard <- struct{}{}: default: }`:                                                                0,
		// O tempo sem folga para a cobertura.
		`if took := time.Since(start); took > 2*time.Second { t.Fatal() }`:                          1,
		`for time.Since(start) >= 900*time.Millisecond { }`:                                         1,
		`if err != nil || time.Since(start) > time.Second { t.Fatal() }`:                            1,
		`if took := time.Since(start); took > 15*time.Second { t.Fatal() }`:                         0,
		`if time.Since(start) < time.Second { t.Fatal("não esperou") }`:                             0,
		`if time.Since(start) > callerWait { t.Fatal() }`:                                           0,
		`synctest.Test(t, func(t *testing.T) { if time.Since(start) > time.Second { t.Fatal() } })`: 0,
	} {
		set := token.NewFileSet()
		file, err := parser.ParseFile(set, "x_test.go", "package x\nfunc TestX(t *testing.T) {\n"+body+"\n}", 0)
		if err != nil {
			t.Fatal(err)
		}
		if got := check(set, file); len(got) != want {
			t.Errorf("%s: %q", body, got)
		}
	}
}
