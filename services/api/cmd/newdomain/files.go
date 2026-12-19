package main

import (
	"errors"
	"fmt"
	"go/ast"
	"go/format"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
)

// The files of a run: where the templates go, the lines added to existing
// files, and how Go source is finished.

// insertion is a snippet added to an existing file, above the line that
// carries its marker.
type insertion struct {
	file     string   // path from the repository root
	marker   string   // the "+scaffold:" marker to insert above
	template string   // file under templates/insert
	imports  []string // import specs the inserted Go code needs
}

// insertions connect a new domain to the code that exists. module is the Go
// module path of the service.
func insertions(module string) []insertion {
	return []insertion{
		{file: inApp("internal/transport/http/router/dependencies.go"), marker: "+scaffold:handlers", template: "handler_field.tmpl"},
		{file: inApp("internal/transport/http/router/router.go"), marker: "+scaffold:routes", template: "routes.tmpl"},
		{
			file: inApp("internal/bootstrap/assemble.go"), marker: "+scaffold:handlers", template: "assemble.tmpl",
			imports: []string{`widgetApp "` + module + `/internal/application/widget"`},
		},
		{file: inApp("internal/transport/http/middleware/error_handler.go"), marker: "+scaffold:error-vars", template: "error_var.tmpl"},
		{
			file: inApp("internal/transport/http/middleware/error_handler.go"), marker: "+scaffold:errors", template: "error_case.tmpl",
			imports: []string{`"` + module + `/internal/domain/widget"`},
		},
		{
			file: inApp("internal/transport/http/router/openapi_test.go"), marker: "+scaffold:responses", template: "openapi_test_responses.tmpl",
			imports: []string{`widgetDTO "` + module + `/internal/transport/http/dto/widget"`},
		},
		{file: inApp("internal/transport/http/router/openapi_test.go"), marker: "+scaffold:requests", template: "openapi_test_requests.tmpl"},
		{file: "docs/api/openapi.yaml", marker: "+scaffold:tags", template: "openapi_tag.yaml.tmpl"},
		{file: "docs/api/openapi.yaml", marker: "+scaffold:paths", template: "openapi_paths.yaml.tmpl"},
		{file: "docs/api/openapi.yaml", marker: "+scaffold:schemas", template: "openapi_schemas.yaml.tmpl"},
	}
}

// newFileTargets maps every template of the domain's own files to the path it
// becomes, from the repository root. templates/app mirrors the service. It
// fails when a target already exists.
func newFileTargets(render renderer) (map[string]string, error) {
	const root = "templates/app"
	targets := map[string]string{}
	err := fs.WalkDir(templates, root, func(path string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() {
			return err
		}
		relative := strings.TrimSuffix(strings.TrimPrefix(path, root+"/"), ".tmpl")
		target := filepath.Join(appDir, render.names.Replace(relative))
		if _, err := os.Stat(target); err == nil {
			return fmt.Errorf("%s already exists: is the name taken?", target)
		}
		targets[path] = target
		return nil
	})
	return targets, err
}

// changedFiles returns the new content of every existing file an insertion
// touches, and what each of them holds now.
func (g *generation) changedFiles() (changed, originals map[string][]byte, err error) {
	// How the import path of every package of this repository starts: the
	// module path without the service's place in it. A new import goes next
	// to those.
	projectImport := `"` + strings.TrimSuffix(g.module, "/"+appDir) + "/"

	changed, originals = map[string][]byte{}, map[string][]byte{}
	for _, in := range insertions(g.module) {
		content, ok := changed[in.file]
		if !ok {
			if content, err = os.ReadFile(in.file); err != nil {
				return nil, nil, err
			}
			originals[in.file] = content
		}

		snippet, err := templates.ReadFile("templates/insert/" + in.template)
		if err != nil {
			return nil, nil, err
		}
		updated, err := insertAbove(string(content), in.marker, g.render.text(string(snippet)))
		if err != nil {
			return nil, nil, fmt.Errorf("%s: %w", in.file, err)
		}
		for _, spec := range in.imports {
			if updated, err = addImport(updated, g.render.names.Replace(spec), projectImport); err != nil {
				return nil, nil, fmt.Errorf("%s: %w", in.file, err)
			}
		}
		changed[in.file] = []byte(updated)
	}

	for file, content := range changed {
		if changed[file], err = formatted(file, content); err != nil {
			return nil, nil, err
		}
	}
	return changed, originals, nil
}

// insertAbove puts snippet above the one line that carries marker, indented like it.
func insertAbove(content, marker, snippet string) (string, error) {
	lines := strings.Split(content, "\n")
	at := -1
	for i, line := range lines {
		if strings.Contains(line, marker) {
			if at >= 0 {
				return "", fmt.Errorf("marker %q appears more than once", marker)
			}
			at = i
		}
	}
	if at < 0 {
		return "", fmt.Errorf("marker %q not found: it tells the generator where to add a domain", marker)
	}

	indent := lines[at][:len(lines[at])-len(strings.TrimLeft(lines[at], " \t"))]
	added := strings.Split(strings.TrimSuffix(snippet, "\n"), "\n")
	for i, line := range added {
		if line != "" {
			added[i] = indent + line
		}
	}
	return strings.Join(slices.Insert(lines, at, added...), "\n"), nil
}

// addImport adds an import next to the other imports of this repository; the
// formatter sorts it into place.
func addImport(content, spec, projectImport string) (string, error) {
	if strings.Contains(content, spec) {
		return content, nil
	}
	lines := strings.Split(content, "\n")
	start := slices.Index(lines, "import (")
	if start < 0 {
		return "", errors.New("no import block to add an import to")
	}
	at := -1
	for i := start + 1; i < len(lines) && lines[i] != ")"; i++ {
		if strings.Contains(lines[i], projectImport) {
			at = i
		}
	}
	if at < 0 {
		return "", errors.New("no import of this repository to add the new one next to")
	}
	return strings.Join(slices.Insert(lines, at+1, "\t"+spec), "\n"), nil
}

// optionalImports are the imports a template lists because some tables need
// them: which ones a file really uses depends on the columns.
var optionalImports = map[string]string{
	"database/sql":                   "sql",
	"fmt":                            "fmt",
	"time":                           "time",
	"github.com/jackc/pgx/v5/pgtype": "pgtype",
}

// formatted drops the optional imports a Go file does not use and runs gofmt
// over it; everything else is left as it is.
func formatted(path string, content []byte) ([]byte, error) {
	if !strings.HasSuffix(path, ".go") {
		return content, nil
	}
	file, err := parser.ParseFile(token.NewFileSet(), path, content, parser.SkipObjectResolution)
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	used := map[string]bool{}
	ast.Inspect(file, func(node ast.Node) bool {
		if selector, ok := node.(*ast.SelectorExpr); ok {
			if pkg, ok := selector.X.(*ast.Ident); ok {
				used[pkg.Name] = true
			}
		}
		return true
	})
	text := string(content)
	for importPath, name := range optionalImports {
		if !used[name] {
			text = strings.Replace(text, "\t"+strconv.Quote(importPath)+"\n", "", 1)
		}
	}

	result, err := format.Source([]byte(text))
	if err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	return result, nil
}

func writeFiles(files map[string][]byte) error {
	for path, content := range files {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			return err
		}
		if err := os.WriteFile(path, content, 0o644); err != nil {
			return err
		}
	}
	return nil
}
