// Command newdomain generates a business domain from its table: one resource
// owned by a user, with create, list (paginated), get, update and delete,
// through every layer.
//
//	make new-domain order           # resource "order", table and routes "orders"
//	make new-domain category categories
//
// Design the table first: write migrations/NNN_orders.sql with the columns the
// domain has. The generator asks sqlc what the columns are and derives the
// rest from them: the entity, the sqlc queries, the repository, the service's
// input, the request and response DTOs, the OpenAPI schemas and the tests.
// Without a table it writes a starter migration with one placeholder column,
// so the command also works as a first step.
//
// The table has to be the kind the generator builds: id and user_id (UUID),
// created_at and updated_at (TIMESTAMPTZ), all NOT NULL. Every other column
// becomes a field a client sets, when its type is one of text, varchar,
// smallint, integer, bigint, double precision, boolean, timestamptz. Columns
// of other types, and references to other tables, are left out and reported:
// what they mean is not something a generator can know.
//
// It also adds the few lines that connect the domain to the rest (router,
// assembly, error mapping, OpenAPI document and its sync test) at the
// "+scaffold:" markers, and runs sqlc. Before it writes anything it checks
// what can be checked; after writing it compiles the result, and puts
// everything back if that fails.
//
// The templates are source files written for a domain called "widget", with
// {{slots}} where the code depends on the columns. Run it from the repository
// root.
package main

import (
	"embed"
	"errors"
	"fmt"
	"maps"
	"os"
	"os/exec"
	"path/filepath"
	"slices"
	"strings"
)

// appDir is where the service lives, from the repository root.
const appDir = "services/api"

// Templates that are not rendered with the rest: the starter migration is
// written only when the table does not exist, and the queries are needed
// before sqlc runs.
const (
	starterTemplate = "templates/root/migrations/NNN_widgets.sql.tmpl"
	queriesTemplate = "templates/app/internal/infrastructure/persistence/sqlc/queries/widget.sql.tmpl"
)

//go:embed templates
var templates embed.FS

// inApp returns a path of the service from the repository root.
func inApp(path string) string {
	return filepath.Join(appDir, path)
}

// modulePath reads the Go module path of the service from its go.mod, so the
// generator needs no change when the project is renamed.
func modulePath() (string, error) {
	raw, err := os.ReadFile(inApp("go.mod"))
	if err != nil {
		return "", fmt.Errorf("run it from the repository root: %w", err)
	}
	for line := range strings.Lines(string(raw)) {
		if module, ok := strings.CutPrefix(strings.TrimSpace(line), "module "); ok {
			return strings.TrimSpace(module), nil
		}
	}
	return "", fmt.Errorf("%s names no module", inApp("go.mod"))
}

func main() {
	if err := run(os.Args[1:]); err != nil {
		fmt.Fprintln(os.Stderr, "new-domain:", err)
		os.Exit(1)
	}
}

func run(args []string) error {
	// 1. What to generate, and whether it can be generated here.
	names, err := parseNames(args)
	if err != nil {
		return err
	}
	module, err := modulePath()
	if err != nil {
		return err
	}
	sqlc, err := findSqlc()
	if err != nil {
		return err
	}
	number, err := nextMigration(migrationsDir)
	if err != nil {
		return err
	}

	// 2. The table: the one the migrations define, or the starter.
	g := &generation{names: names, module: module, sqlc: sqlc, render: renderer{names: names.replacer(number)}}
	if g.table, err = loadTable(sqlc, names, g.render); err != nil {
		return err
	}
	g.render.nullable = hasNullable(g.table)
	g.render.slots = querySlots(g.table)

	// 3. Whatever can be refused is refused before a file is written: a name
	// that is taken, a marker that is missing.
	targets, err := newFileTargets(g.render)
	if err != nil {
		return err
	}
	if _, _, err := g.changedFiles(); err != nil {
		return err
	}

	// 4. Write and check. A failure from here on puts everything back.
	if err := g.write(targets); err != nil {
		g.undo()
		return fmt.Errorf("%w\n\nNothing was changed: the files the generator wrote are removed again", err)
	}
	g.report()
	return nil
}

// generation is one run of the generator.
type generation struct {
	names  domainNames
	module string
	sqlc   string
	table  *table
	render renderer

	created []string          // files this run wrote, removed when it fails
	changed map[string][]byte // files this run changed, with what they held before
}

// renderer turns a template into its text for one domain.
type renderer struct {
	names    *strings.Replacer // "widget" in all its forms, and the migration number
	slots    map[string]string
	nullable bool
}

// text renders a template. The domain's name goes in first: what the slots
// hold is written for the domain already and may well contain "widget".
func (r renderer) text(template string) string {
	return fill(r.names.Replace(template), r.slots, r.nullable)
}

// loadTable reads the columns of the domain's table from the migrations. When
// no migration defines the table, the columns are those of the starter
// migration, which the run then writes.
func loadTable(sqlc string, names domainNames, render renderer) (*table, error) {
	columns, err := readColumns(sqlc, names.plural, nil)
	if err != nil {
		return nil, err
	}

	var starter []byte
	extra := map[string][]byte{}
	if columns == nil {
		raw, err := templates.ReadFile(starterTemplate)
		if err != nil {
			return nil, err
		}
		starter = []byte(render.names.Replace(string(raw)))
		if columns, err = readColumns(sqlc, names.plural, starter); err != nil {
			return nil, err
		}
		extra[starterPath(render)] = starter
	}

	t, err := newTable(names.plural, columns)
	if err != nil {
		return nil, err
	}
	if err := t.readSource(extra); err != nil {
		return nil, err
	}
	t.starter = starter
	return t, nil
}

// write does everything that changes the repository.
func (g *generation) write(targets map[string]string) error {
	// 1. The migration (when the table is new) and the queries, then sqlc:
	// its output says how the columns are named and typed in Go.
	first := map[string][]byte{}
	if g.table.starter != nil {
		first[starterPath(g.render)] = g.table.starter
	}
	queries, err := g.renderFile(queriesTemplate, targets[queriesTemplate])
	if err != nil {
		return err
	}
	first[targets[queriesTemplate]] = queries
	if err := g.create(first); err != nil {
		return err
	}
	if out, err := exec.Command(g.sqlc, "generate").CombinedOutput(); err != nil {
		return fmt.Errorf("sqlc generate: %w\n%s", err, out)
	}
	generated, err := g.table.readSqlcOutput(g.names)
	if err != nil {
		return err
	}
	maps.Copy(g.render.slots, codeSlots(g.table, g.names, generated))

	// 2. The rest of the domain, and the lines that connect it.
	rest := map[string][]byte{}
	for template, target := range targets {
		if template == queriesTemplate {
			continue
		}
		if rest[target], err = g.renderFile(template, target); err != nil {
			return err
		}
	}
	changed, originals, err := g.changedFiles()
	if err != nil {
		return err
	}
	g.changed = originals
	if err := g.create(rest); err != nil {
		return err
	}
	if err := writeFiles(changed); err != nil {
		return err
	}

	// 3. It has to compile, tests included.
	return g.vet()
}

// renderFile renders one template into the file it becomes.
func (g *generation) renderFile(template, target string) ([]byte, error) {
	raw, err := templates.ReadFile(template)
	if err != nil {
		return nil, err
	}
	text := g.render.text(string(raw))
	if left := unfilled(text); len(left) > 0 {
		return nil, fmt.Errorf("%s: nothing to put in %s", template, strings.Join(left, ", "))
	}
	return formatted(target, []byte(text))
}

// create writes new files and remembers them.
func (g *generation) create(files map[string][]byte) error {
	g.created = append(g.created, slices.Sorted(maps.Keys(files))...)
	return writeFiles(files)
}

// vet compiles the packages the domain touches, their tests included.
func (g *generation) vet() error {
	cmd := exec.Command("go", "vet",
		"./internal/domain/"+g.names.name,
		"./internal/application/"+g.names.name,
		"./internal/infrastructure/persistence/postgres",
		"./internal/transport/http/...",
		"./internal/bootstrap",
	)
	cmd.Dir = appDir
	if out, err := cmd.CombinedOutput(); err != nil {
		return fmt.Errorf("the generated code does not compile (go vet: %w):\n%s", err, out)
	}
	return nil
}

// undo puts the repository back as it was before this run wrote anything.
func (g *generation) undo() {
	dirs := map[string]bool{}
	for _, path := range g.created {
		_ = os.Remove(path)
		dirs[filepath.Dir(path)] = true
	}
	for dir := range dirs {
		_ = os.Remove(dir) // only the directories this run left empty go
	}
	for path, content := range g.changed {
		_ = os.WriteFile(path, content, 0o644)
	}
	// sqlc does not remove the code of a query file that is gone.
	_ = os.Remove(filepath.Join(sqlcOut(), g.names.name+".sql.go"))
	_, _ = exec.Command(g.sqlc, "generate").CombinedOutput()
}

// sqlcOut is where sqlc writes the data access code.
func sqlcOut() string {
	return inApp("internal/infrastructure/persistence/sqlc/db")
}

// starterPath is where the starter migration goes.
func starterPath(render renderer) string {
	return render.names.Replace(strings.TrimSuffix(strings.TrimPrefix(starterTemplate, "templates/root/"), ".tmpl"))
}

// findSqlc locates the sqlc binary: where `make install-tools` puts it, or on PATH.
func findSqlc() (string, error) {
	if home, err := os.UserHomeDir(); err == nil {
		installed := filepath.Join(home, "go", "bin", "sqlc")
		if _, err := os.Stat(installed); err == nil {
			return installed, nil
		}
	}
	if found, err := exec.LookPath("sqlc"); err == nil {
		return found, nil
	}
	return "", errors.New("sqlc is not installed: run `make install-tools`")
}

// nextMigration returns the number the next file of dir gets, as "004".
func nextMigration(dir string) (string, error) {
	files, err := filepath.Glob(filepath.Join(dir, "[0-9][0-9][0-9]_*.sql"))
	if err != nil {
		return "", err
	}
	highest := 0
	for _, file := range files {
		var number int
		if _, err := fmt.Sscanf(filepath.Base(file), "%03d_", &number); err == nil {
			highest = max(highest, number)
		}
	}
	if highest >= 999 {
		return "", errors.New("migrations/ is out of three-digit numbers")
	}
	return fmt.Sprintf("%03d", highest+1), nil
}

func (g *generation) report() {
	t, names := g.table, g.names
	fmt.Printf("Domain %q is in place: /api/v1/%s, table %s.\n\n", names.name, names.plural, names.plural)
	if t.starter != nil {
		fmt.Printf("No migration defines the table %q, so it starts from a starter with one placeholder\n"+
			"column (%s). To generate from a table of your own, write its migration first.\n", names.plural, starterPath(g.render))
	} else {
		fmt.Printf("Generated from the table %q in %s.\n", names.plural, t.source)
	}

	fmt.Println("\nFields, from the columns:")
	for _, c := range t.fields {
		null := "NOT NULL"
		if c.nullable {
			null = "NULL"
		}
		fmt.Printf("  %-24s %-9s %s\n", c.name, null, c.goType())
	}
	if len(t.leftOut) > 0 {
		fmt.Println("\nColumns left out (nothing reads or writes them; add them by hand):")
		for _, line := range t.leftOut {
			fmt.Println("  " + line)
		}
	}

	fmt.Println("\nCreated:")
	for _, path := range slices.Sorted(slices.Values(g.created)) {
		fmt.Println("  " + path)
	}
	fmt.Println("\nChanged:")
	for _, path := range slices.Sorted(maps.Keys(g.changed)) {
		fmt.Println("  " + path)
	}
	fmt.Printf("  %s (generated by sqlc)\n\nNext:\n", sqlcOut())

	steps := []string{
		fmt.Sprintf("The rules of the domain go into the service (application/%s); the generated code\n"+
			"     checks only what the columns say: required, and the length of a varchar.", names.name),
	}
	if len(t.caveats) > 0 {
		steps = append(steps, fmt.Sprintf("The table has %s constraints. The tests store made-up values (sample%s in the\n"+
			"     repository test, sampleInput in the service test): give them values the table accepts.",
			strings.Join(t.caveats, " and "), title(names.name)))
	}
	steps = append(steps,
		"docs/api/openapi.yaml: the descriptions of the new paths and fields are yours to write.",
		"make fmt && make lint && make test && make test-db",
	)
	if _, err := os.Stat("web"); err == nil {
		// A frontend in the same repository takes its types from the document.
		steps = append(steps, "make gen-api: the frontend's types follow docs/api/openapi.yaml.")
	}
	steps = append(steps, "A database that is already deployed needs the table too: add a script\n     under migrations/upgrades/.")
	for i, step := range steps {
		fmt.Printf("  %d. %s\n", i+1, step)
	}
}
