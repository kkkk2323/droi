package sessionview

import (
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"strconv"
	"strings"
	"testing"

	"github.com/kkkk2323/droi/apps/native/pkg/icons"
)

// sessionViewIconNames reads every icon name sessionview passes to kit/icons
// helpers, sets on a wsRow's icon field, or puts in the group-header icon map.
func sessionViewIconNames(t *testing.T) map[string]string {
	t.Helper()
	entries, err := os.ReadDir(".")
	if err != nil {
		t.Fatal(err)
	}
	names := map[string]string{}
	add := func(file string, lit *ast.BasicLit) {
		if lit == nil || lit.Kind != token.STRING {
			return
		}
		if s, err := strconv.Unquote(lit.Value); err == nil && s != "" {
			names[s] = file
		}
	}
	addExpr := func(file string, e ast.Expr) {
		if lit, ok := e.(*ast.BasicLit); ok {
			add(file, lit)
		}
	}
	addMapValues := func(file string, e ast.Expr) {
		lit, ok := e.(*ast.CompositeLit)
		if !ok {
			return
		}
		for _, elt := range lit.Elts {
			if kv, ok := elt.(*ast.KeyValueExpr); ok {
				addExpr(file, kv.Value)
			} else {
				addExpr(file, elt)
			}
		}
	}
	isIconName := func(name string) bool {
		return name == "icon" || strings.Contains(strings.ToLower(name), "icon")
	}
	lhsName := func(e ast.Expr) string {
		switch x := e.(type) {
		case *ast.Ident:
			return x.Name
		case *ast.SelectorExpr:
			return x.Sel.Name
		}
		return ""
	}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".go") || strings.HasSuffix(e.Name(), "_test.go") {
			continue
		}
		fset := token.NewFileSet()
		f, err := parser.ParseFile(fset, e.Name(), nil, 0)
		if err != nil {
			t.Fatal(err)
		}
		ast.Inspect(f, func(n ast.Node) bool {
			switch x := n.(type) {
			case *ast.CallExpr:
				sel, ok := x.Fun.(*ast.SelectorExpr)
				if !ok || len(x.Args) == 0 {
					return true
				}
				switch sel.Sel.Name {
				case "Icon", "IconButton", "View", "ViewStroked", "Dynamic", "DynamicStroked", "Stroked":
					addExpr(e.Name(), x.Args[0])
				case "badgeIconObject":
					if len(x.Args) > 1 {
						addExpr(e.Name(), x.Args[1])
					}
				}
			case *ast.AssignStmt:
				for i, lhs := range x.Lhs {
					if i >= len(x.Rhs) || !isIconName(lhsName(lhs)) {
						continue
					}
					if lit, ok := x.Rhs[i].(*ast.BasicLit); ok {
						add(e.Name(), lit)
					} else {
						addMapValues(e.Name(), x.Rhs[i])
					}
				}
			case *ast.GenDecl:
				for _, spec := range x.Specs {
					vs, ok := spec.(*ast.ValueSpec)
					if !ok {
						continue
					}
					for i, ident := range vs.Names {
						if !isIconName(ident.Name) || i >= len(vs.Values) {
							continue
						}
						if lit, ok := vs.Values[i].(*ast.BasicLit); ok {
							add(e.Name(), lit)
						} else {
							addMapValues(e.Name(), vs.Values[i])
						}
					}
				}
			case *ast.FuncDecl:
				if !strings.Contains(strings.ToLower(x.Name.Name), "icon") || x.Body == nil {
					return true
				}
				ast.Inspect(x.Body, func(n ast.Node) bool {
					if ret, ok := n.(*ast.ReturnStmt); ok {
						for _, res := range ret.Results {
							addExpr(e.Name(), res)
						}
					}
					return true
				})
			}
			return true
		})
	}
	return names
}

func iconExists(name string) (ok bool) {
	defer func() {
		if recover() != nil {
			ok = false
		}
	}()
	return icons.Get(name) != nil
}

func TestSessionViewIconsExist(t *testing.T) {
	names := sessionViewIconNames(t)
	required := []string{"list-todo", "bot", "send", "users", "square", "pencil", "archive", "file-text", "folder", "globe"}
	for _, name := range required {
		if _, ok := names[name]; !ok {
			t.Errorf("icon scan missed required icon %q (found %v)", name, names)
		}
	}
	for name, file := range names {
		if !iconExists(name) {
			t.Errorf("%s: icon %q has no SVG", file, name)
		}
	}
	// These two are built as "trending-" + trend in render_tree.go.
	for _, name := range []string{"trending-up", "trending-down"} {
		if !iconExists(name) {
			t.Errorf("render_tree.go: icon %q has no SVG", name)
		}
	}
}
