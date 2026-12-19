package main

import (
	"encoding/json"
	"errors"
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"go/types"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"regexp"
	"strconv"
	"strings"
)

// migrationsDir holds the schema, from the repository root.
const migrationsDir = "migrations"

// kind is a column type the generator knows how to carry through the layers.
type kind struct {
	pgTypes  []string // what sqlc's catalog calls the type
	goType   string   // the entity's field type when the column is NOT NULL
	nullType string   // the entity's field type when it allows NULL
	pgType   string   // sqlc's field type when the column allows NULL
	value    string   // the field of nullType and pgType that holds the value
	openapi  []string // the OpenAPI property, one line each
	sample   string   // a Go expression in n: a made-up value that differs for every n
}

var kinds = []*kind{
	{
		pgTypes: []string{"text", "varchar"}, goType: "string", nullType: "sql.NullString", pgType: "pgtype.Text", value: "String",
		openapi: []string{"type: string"},
	},
	{
		pgTypes: []string{"int2"}, goType: "int16", nullType: "sql.NullInt16", pgType: "pgtype.Int2", value: "Int16",
		openapi: []string{"type: integer"}, sample: "int16(n)",
	},
	{
		pgTypes: []string{"int4"}, goType: "int32", nullType: "sql.NullInt32", pgType: "pgtype.Int4", value: "Int32",
		openapi: []string{"type: integer", "format: int32"}, sample: "int32(n)",
	},
	{
		pgTypes: []string{"int8"}, goType: "int64", nullType: "sql.NullInt64", pgType: "pgtype.Int8", value: "Int64",
		openapi: []string{"type: integer", "format: int64"}, sample: "int64(n)",
	},
	{
		pgTypes: []string{"float8"}, goType: "float64", nullType: "sql.NullFloat64", pgType: "pgtype.Float8", value: "Float64",
		openapi: []string{"type: number", "format: double"}, sample: "float64(n) + 0.5",
	},
	{
		pgTypes: []string{"bool"}, goType: "bool", nullType: "sql.NullBool", pgType: "pgtype.Bool", value: "Bool",
		openapi: []string{"type: boolean"}, sample: "n%2 == 1",
	},
	timeKind,
}

// timeKind is a timestamp with time zone. sqlc gives it the same type whether
// or not it allows NULL, so its conversions differ from the other kinds'.
var timeKind = &kind{
	pgTypes: []string{"timestamptz"}, goType: "time.Time", nullType: "sql.NullTime", pgType: "pgtype.Timestamptz", value: "Time",
	openapi: []string{"type: string", "format: date-time"}, sample: "time.Date(2026, time.January, n, 12, 0, 0, 0, time.UTC)",
}

func kindOf(pgType string) *kind {
	for _, k := range kinds {
		for _, name := range k.pgTypes {
			if name == pgType {
				return k
			}
		}
	}
	return nil
}

func supportedTypes() string {
	var names []string
	for _, k := range kinds {
		names = append(names, k.pgTypes...)
	}
	return strings.Join(names, ", ")
}

// column is a column of the table that becomes a field of the domain.
type column struct {
	name     string // paid_at
	goName   string // the field name sqlc gave it (PaidAt); known once sqlc ran
	kind     *kind
	nullable bool
	maxLen   int    // n of varchar(n); 0 when the type sets no limit
	comment  string // COMMENT ON COLUMN, when the schema has one
}

// isText reports a string column.
func (c column) isText() bool { return c.kind.goType == "string" }

// isTime reports a timestamp column.
func (c column) isTime() bool { return c.kind == timeKind }

// goType is the type of the entity's field.
func (c column) goType() string {
	if c.nullable {
		return c.kind.nullType
	}
	return c.kind.goType
}

// sqlcType is the type sqlc gives the column in rows and parameters.
func (c column) sqlcType() string {
	if c.nullable || c.isTime() {
		return c.kind.pgType
	}
	return c.kind.goType
}

// table is what the generator learned about the domain's table.
type table struct {
	name    string   // orders
	fields  []column // what a client sets, in the table's order
	leftOut []string // columns the generator carries nowhere, each with the reason
	source  string   // the migration that creates it; empty when it is the starter
	starter []byte   // the starter migration to write, when the table did not exist
	caveats []string // what the made-up test values may run into
}

// catalogDoc is the part of sqlc's JSON output the generator reads.
type catalogDoc struct {
	Catalog struct {
		DefaultSchema string `json:"default_schema"`
		Schemas       []struct {
			Name   string `json:"name"`
			Tables []struct {
				Rel struct {
					Name string `json:"name"`
				} `json:"rel"`
				Columns []catalogColumn `json:"columns"`
			} `json:"tables"`
		} `json:"schemas"`
	} `json:"catalog"`
}

type catalogColumn struct {
	Name    string `json:"name"`
	NotNull bool   `json:"not_null"`
	IsArray bool   `json:"is_array"`
	Comment string `json:"comment"`
	Type    struct {
		Name string `json:"name"`
	} `json:"type"`
}

// readColumns asks sqlc what the columns of a table are: sqlc parses the
// migrations with PostgreSQL's own grammar, so the generator reads the schema
// exactly as the generated queries will. extraSchema is one more schema file
// to read, or nil. It returns nil when there is no such table. Nothing in the
// repository is touched: sqlc works in a temporary directory.
func readColumns(sqlc, tableName string, extraSchema []byte) ([]catalogColumn, error) {
	work, err := os.MkdirTemp("", "newdomain")
	if err != nil {
		return nil, err
	}
	defer func() { _ = os.RemoveAll(work) }()

	// sqlc resolves the paths of its configuration against the file's own
	// directory, so the migrations are linked into it.
	migrations, err := filepath.Abs(migrationsDir)
	if err != nil {
		return nil, err
	}
	if err := os.Symlink(migrations, filepath.Join(work, "migrations")); err != nil {
		return nil, err
	}
	files := map[string][]byte{
		// sqlc wants at least one query to generate anything.
		"probe.sql": []byte("-- name: Probe :one\nSELECT 1;\n"),
		"sqlc.yaml": []byte(`version: "2"
sql:
  - engine: "postgresql"
    schema: ["migrations/*.sql", "extra/*.sql"]
    queries: ["probe.sql"]
    gen:
      json:
        out: "."
        filename: "catalog.json"
`),
		"extra/extra.sql": extraSchema,
	}
	for name, content := range files {
		path := filepath.Join(work, name)
		if err := os.MkdirAll(filepath.Dir(path), 0o700); err != nil {
			return nil, err
		}
		if err := os.WriteFile(path, content, 0o600); err != nil {
			return nil, err
		}
	}
	if out, err := exec.Command(sqlc, "generate", "-f", filepath.Join(work, "sqlc.yaml")).CombinedOutput(); err != nil {
		return nil, fmt.Errorf("sqlc could not read the schema in %s: %w\n%s", migrationsDir, err, out)
	}

	raw, err := os.ReadFile(filepath.Join(work, "catalog.json"))
	if err != nil {
		return nil, err
	}
	var doc catalogDoc
	if err := json.Unmarshal(raw, &doc); err != nil {
		return nil, fmt.Errorf("sqlc's description of the schema: %w", err)
	}
	for _, schema := range doc.Catalog.Schemas {
		if schema.Name != doc.Catalog.DefaultSchema {
			continue
		}
		for _, t := range schema.Tables {
			if t.Rel.Name == tableName {
				return t.Columns, nil
			}
		}
	}
	return nil, nil
}

// managed are the columns every generated domain has and no client sets: the
// key, the owner and the two timestamps.
var managed = []struct{ name, pgType string }{
	{"id", "uuid"}, {"user_id", "uuid"}, {"created_at", "timestamptz"}, {"updated_at", "timestamptz"},
}

var plainColumnName = regexp.MustCompile(`^[a-z][a-z0-9_]*$`)

// newTable sorts the columns of a table into the ones the service and the
// database manage, the ones that become fields, and the ones left out.
func newTable(name string, columns []catalogColumn) (*table, error) {
	byName := map[string]catalogColumn{}
	for _, c := range columns {
		byName[c.Name] = c
	}
	for _, want := range managed {
		got, ok := byName[want.name]
		if !ok || got.Type.Name != want.pgType || !got.NotNull || got.IsArray {
			return nil, fmt.Errorf("table %q needs the column %q %s NOT NULL: the generator builds a resource that "+
				"belongs to a user (id, user_id) and carries its timestamps (created_at, updated_at)", name, want.name, want.pgType)
		}
		delete(byName, want.name)
	}

	t := &table{name: name}
	for _, c := range columns {
		if _, ok := byName[c.Name]; !ok {
			continue // a managed column
		}
		k := kindOf(c.Type.Name)
		switch {
		case !plainColumnName.MatchString(c.Name):
			t.leftOut = append(t.leftOut, c.Name+": its name is not a plain lower-case identifier")
		case c.IsArray:
			t.leftOut = append(t.leftOut, fmt.Sprintf("%s (%s[]): arrays have no mapping", c.Name, c.Type.Name))
		case c.Type.Name == "uuid":
			t.leftOut = append(t.leftOut, c.Name+" (uuid): a reference to another row; what it may point at is a rule to write by hand")
		case k == nil:
			t.leftOut = append(t.leftOut, fmt.Sprintf("%s (%s): no mapping for this type", c.Name, c.Type.Name))
		default:
			t.fields = append(t.fields, column{name: c.Name, kind: k, nullable: !c.NotNull, comment: strings.TrimSpace(c.Comment)})
			continue
		}
		if c.NotNull {
			t.leftOut[len(t.leftOut)-1] += "; it is NOT NULL, so creating a row works only if the table gives it a default"
		}
	}
	if len(t.fields) == 0 {
		return nil, fmt.Errorf("table %q has no column the generator can turn into a field (it maps: %s)", name, supportedTypes())
	}
	return t, nil
}

// readSource finds the migration that creates the table and takes from its
// text what sqlc's catalog does not carry: the length of varchar columns, and
// constraints the generated tests' made-up values might violate.
func (t *table) readSource(extra map[string][]byte) error {
	create := regexp.MustCompile(`(?is)create\s+table\s+(?:if\s+not\s+exists\s+)?(?:"?public"?\.)?"?` + t.name + `"?\s*\((.*?)\)\s*;`)

	files, err := filepath.Glob(filepath.Join(migrationsDir, "*.sql"))
	if err != nil {
		return err
	}
	texts := map[string][]byte{}
	for _, file := range files {
		if texts[file], err = os.ReadFile(file); err != nil {
			return err
		}
	}
	for file, text := range extra {
		texts[file] = text
	}

	for file, text := range texts {
		found := create.FindSubmatch(text)
		if found == nil {
			continue
		}
		if _, isExtra := extra[file]; !isExtra {
			t.source = file
		}
		t.readDefinition(string(found[1]))
		return nil
	}
	return nil
}

// readDefinition reads the body of the CREATE TABLE statement.
func (t *table) readDefinition(body string) {
	for i, c := range t.fields {
		if !c.isText() {
			continue
		}
		length := regexp.MustCompile(`(?im)^\s*"?` + c.name + `"?\s+(?:varchar|character\s+varying)\s*\(\s*(\d+)\s*\)`)
		if found := length.FindStringSubmatch(body); found != nil {
			t.fields[i].maxLen, _ = strconv.Atoi(found[1])
		}
	}
	upper := strings.ToUpper(body)
	for _, constraint := range []string{"CHECK", "UNIQUE"} {
		if regexp.MustCompile(`\b` + constraint + `\b`).MatchString(upper) {
			t.caveats = append(t.caveats, constraint)
		}
	}
}

// sqlcOutput is what sqlc made of the domain's queries.
type sqlcOutput struct {
	rowType     string // what GetX returns: the table's model, or a row type of its own
	listRowType string // the element type ListX returns
}

// readSqlcOutput reads the code sqlc generated for the domain and gives every
// field the name sqlc chose for its column. It fails when sqlc typed a column
// differently from what the generated repository expects, which a type
// override in sqlc.yaml can cause.
func (t *table) readSqlcOutput(names domainNames) (*sqlcOutput, error) {
	dir := inApp("internal/infrastructure/persistence/sqlc/db")
	fset := token.NewFileSet()
	var files []*ast.File
	for _, name := range []string{names.name + ".sql.go", "models.go"} {
		file, err := parser.ParseFile(fset, filepath.Join(dir, name), nil, parser.SkipObjectResolution)
		if err != nil {
			return nil, err
		}
		files = append(files, file)
	}

	out := &sqlcOutput{
		rowType:     resultType(files[0], "Get"+title(names.name)),
		listRowType: resultType(files[0], "List"+title(names.plural)+"ByUserID"),
	}
	if out.rowType == "" || out.listRowType == "" {
		return nil, errors.New("sqlc did not generate the queries the way the generator expects")
	}

	row := structType(files, out.rowType)
	if row == nil {
		return nil, fmt.Errorf("sqlc's type %s is not in %s", out.rowType, dir)
	}
	generated := map[string]*ast.Field{}
	for _, field := range row.Fields.List {
		if field.Tag == nil || len(field.Names) != 1 {
			continue
		}
		tag, _ := strconv.Unquote(field.Tag.Value)
		generated[reflect.StructTag(tag).Get("json")] = field
	}
	for i, c := range t.fields {
		field, ok := generated[c.name]
		if !ok {
			return nil, fmt.Errorf("sqlc's %s has no field for the column %q", out.rowType, c.name)
		}
		if got := types.ExprString(field.Type); got != c.sqlcType() {
			return nil, fmt.Errorf("sqlc gives the column %q the type %s where the generator expects %s (a type override in sqlc.yaml?)",
				c.name, got, c.sqlcType())
		}
		t.fields[i].goName = field.Names[0].Name
	}
	return out, nil
}

// resultType returns the name of the first result of a method, without the
// slice brackets of a list.
func resultType(file *ast.File, method string) string {
	for _, decl := range file.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Name.Name != method || fn.Type.Results == nil || len(fn.Type.Results.List) == 0 {
			continue
		}
		result := fn.Type.Results.List[0].Type
		if list, ok := result.(*ast.ArrayType); ok {
			result = list.Elt
		}
		if name, ok := result.(*ast.Ident); ok {
			return name.Name
		}
	}
	return ""
}

// structType finds a struct declaration by name.
func structType(files []*ast.File, name string) *ast.StructType {
	for _, file := range files {
		for _, decl := range file.Decls {
			gen, ok := decl.(*ast.GenDecl)
			if !ok {
				continue
			}
			for _, spec := range gen.Specs {
				if ts, ok := spec.(*ast.TypeSpec); ok && ts.Name.Name == name {
					if st, ok := ts.Type.(*ast.StructType); ok {
						return st
					}
				}
			}
		}
	}
	return nil
}
