package internal_test

import (
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"reflect"
	"strconv"
	"strings"
	"testing"
)

// nonHTTPErrorHandlerSentinels documents exported domain Err* sentinels that
// are translated before reaching middleware.ErrorHandler.
var nonHTTPErrorHandlerSentinels = map[string]string{
	"apikey.ErrInvalidCredentials": "translated to 401 in middleware.ApiKeyAuth",
	"auth.ErrChallengeNotFound":    "translated by wallet/passkey/oauth use cases",
	"auth.ErrSessionNotFound":      "translated by application/session",
	"auth.ErrRefreshTokenReused":   "translated by application/session",
	"oauth.ErrClientUnavailable":   "handled by OAuth handler (RFC 6749 error response)",
	"passkey.ErrAlreadyExists":     "translated to conflict error in application/passkey",
}

func TestArchitecture_NoTimeSleepOutsideSynctest(t *testing.T) {
	walkGoFiles(t, ".", true, func(path string, fset *token.FileSet, file *ast.File) {
		if !strings.HasSuffix(path, "_test.go") {
			return
		}
		var check func(n ast.Node, inSynctest bool)
		check = func(n ast.Node, inSynctest bool) {
			if n == nil {
				return
			}
			if call, ok := n.(*ast.CallExpr); ok {
				if isSelector(call.Fun, "synctest", "Test") {
					inSynctest = true
				}
				if isSelector(call.Fun, "time", "Sleep") && !inSynctest {
					pos := fset.Position(call.Pos())
					t.Errorf("%s:%d: time.Sleep outside synctest.Test; use testing/synctest", pos.Filename, pos.Line)
				}
			}
			ast.Inspect(n, func(child ast.Node) bool {
				if child == nil || child == n {
					return true
				}
				check(child, inSynctest)
				return false
			})
		}
		check(file, false)
	})
}

func TestArchitecture_NoBindingTagsInDomain(t *testing.T) {
	walkGoFiles(t, "domain", false, func(path string, fset *token.FileSet, file *ast.File) {
		ast.Inspect(file, func(n ast.Node) bool {
			st, ok := n.(*ast.StructType)
			if !ok {
				return true
			}
			for _, field := range st.Fields.List {
				if field.Tag == nil {
					continue
				}
				raw, err := strconv.Unquote(field.Tag.Value)
				if err != nil {
					continue
				}
				if _, hasBinding := reflect.StructTag(raw).Lookup("binding"); hasBinding {
					pos := fset.Position(field.Pos())
					t.Errorf("%s:%d: domain struct field must not carry a binding tag", pos.Filename, pos.Line)
				}
			}
			return true
		})
	})
}

func TestArchitecture_DomainSentinelsHandledInErrorHandler(t *testing.T) {
	sentinels := map[string]token.Position{}
	walkGoFiles(t, "domain", false, func(_ string, fset *token.FileSet, file *ast.File) {
		pkg := file.Name.Name
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok || gen.Tok != token.VAR {
				continue
			}
			for _, spec := range gen.Specs {
				vs := spec.(*ast.ValueSpec)
				for _, ident := range vs.Names {
					if strings.HasPrefix(ident.Name, "Err") && ident.IsExported() {
						sentinels[pkg+"."+ident.Name] = fset.Position(ident.Pos())
					}
				}
			}
		}
	})

	fset := token.NewFileSet()
	ehFile, err := parser.ParseFile(fset, filepath.Join("transport", "http", "middleware", "error_handler.go"), nil, 0)
	if err != nil {
		t.Fatalf("parse error_handler.go: %v", err)
	}
	aliasToPkg := map[string]string{}
	for _, imp := range ehFile.Imports {
		importPath, _ := strconv.Unquote(imp.Path.Value)
		base := filepath.Base(importPath)
		if imp.Name != nil {
			aliasToPkg[imp.Name.Name] = base
		} else {
			aliasToPkg[base] = base
		}
	}
	referenced := map[string]bool{}
	ast.Inspect(ehFile, func(n ast.Node) bool {
		sel, ok := n.(*ast.SelectorExpr)
		if !ok {
			return true
		}
		if id, ok := sel.X.(*ast.Ident); ok {
			if pkg, known := aliasToPkg[id.Name]; known {
				referenced[pkg+"."+sel.Sel.Name] = true
			}
		}
		return true
	})

	for key, pos := range sentinels {
		if referenced[key] {
			continue
		}
		if _, allowed := nonHTTPErrorHandlerSentinels[key]; allowed {
			continue
		}
		t.Errorf("%s:%d: domain sentinel %s is not mapped in middleware/error_handler.go", pos.Filename, pos.Line, key)
	}
	for key := range nonHTTPErrorHandlerSentinels {
		if _, exists := sentinels[key]; !exists {
			t.Errorf("nonHTTPErrorHandlerSentinels entry %s no longer exists in internal/domain", key)
		}
	}
}

func TestArchitecture_NoFloatMoneyFields(t *testing.T) {
	moneyTerms := []string{"money", "amount", "price", "balance", "fee"}
	for _, root := range []string{"domain", filepath.Join("transport", "http", "dto")} {
		walkGoFiles(t, root, false, func(_ string, fset *token.FileSet, file *ast.File) {
			ast.Inspect(file, func(n ast.Node) bool {
				st, ok := n.(*ast.StructType)
				if !ok {
					return true
				}
				for _, field := range st.Fields.List {
					if !isFloatExpr(field.Type) {
						continue
					}
					for _, name := range field.Names {
						lower := strings.ToLower(name.Name)
						for _, term := range moneyTerms {
							if strings.Contains(lower, term) {
								pos := fset.Position(name.Pos())
								t.Errorf("%s:%d: monetary field %s must not use float", pos.Filename, pos.Line, name.Name)
								break
							}
						}
					}
				}
				return true
			})
		})
	}
}

func walkGoFiles(t *testing.T, root string, includeTests bool, visit func(string, *token.FileSet, *ast.File)) {
	t.Helper()
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") {
			return nil
		}
		if !includeTests && strings.HasSuffix(path, "_test.go") {
			return nil
		}
		file, parseErr := parser.ParseFile(fset, path, nil, 0)
		if parseErr != nil {
			t.Fatalf("parse %s: %v", path, parseErr)
		}
		visit(path, fset, file)
		return nil
	})
	if err != nil {
		t.Fatalf("walk %s: %v", root, err)
	}
}

func isSelector(expr ast.Expr, pkg, name string) bool {
	sel, ok := expr.(*ast.SelectorExpr)
	if !ok || sel.Sel.Name != name {
		return false
	}
	id, ok := sel.X.(*ast.Ident)
	return ok && id.Name == pkg
}

func isFloatExpr(expr ast.Expr) bool {
	switch e := expr.(type) {
	case *ast.Ident:
		return e.Name == "float32" || e.Name == "float64"
	case *ast.StarExpr:
		return isFloatExpr(e.X)
	case *ast.ArrayType:
		return isFloatExpr(e.Elt)
	default:
		return false
	}
}
