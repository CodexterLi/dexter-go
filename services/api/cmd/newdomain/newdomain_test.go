package main

import (
	"slices"
	"strings"
	"testing"
)

// col builds a column as sqlc's catalog describes it.
func col(name, pgType string, notNull bool) catalogColumn {
	c := catalogColumn{Name: name, NotNull: notNull}
	c.Type.Name = pgType
	return c
}

// managedColumns are the four columns every generated domain has.
func managedColumns() []catalogColumn {
	return []catalogColumn{
		col("id", "uuid", true), col("user_id", "uuid", true),
		col("created_at", "timestamptz", true), col("updated_at", "timestamptz", true),
	}
}

func TestNewTable_SortsColumns(t *testing.T) {
	tags := col("tags", "text", false)
	tags.IsArray = true
	columns := append(managedColumns(),
		col("status", "varchar", true),
		col("note", "text", false),
		col("paid_at", "timestamptz", false),
		col("price", "numeric", true),
		col("product_id", "uuid", false),
		tags,
	)

	got, err := newTable("orders", columns)
	if err != nil {
		t.Fatalf("newTable() error = %v", err)
	}

	var fields []string
	for _, c := range got.fields {
		fields = append(fields, c.name+" "+c.goType())
	}
	want := []string{"status string", "note sql.NullString", "paid_at sql.NullTime"}
	if !slices.Equal(fields, want) {
		t.Errorf("fields = %v, want %v", fields, want)
	}
	if len(got.leftOut) != 3 {
		t.Fatalf("left out %d columns, want 3: %v", len(got.leftOut), got.leftOut)
	}
	// A column that is left out and NOT NULL needs a default to be inserted without.
	if !strings.Contains(got.leftOut[0], "price") || !strings.Contains(got.leftOut[0], "default") {
		t.Errorf("leftOut[0] = %q, want price with the note about its default", got.leftOut[0])
	}
	if strings.Contains(got.leftOut[1], "default") {
		t.Errorf("leftOut[1] = %q: a column that allows NULL needs no default", got.leftOut[1])
	}
}

func TestNewTable_Refuses(t *testing.T) {
	withoutOwner := slices.DeleteFunc(managedColumns(), func(c catalogColumn) bool { return c.Name == "user_id" })
	nullableOwner := managedColumns()
	nullableOwner[1].NotNull = false

	tests := []struct {
		name    string
		columns []catalogColumn
		want    string
	}{
		{"no owner", append(withoutOwner, col("name", "text", true)), `"user_id"`},
		{"an owner that may be missing", append(nullableOwner, col("name", "text", true)), `"user_id"`},
		{"nothing to turn into a field", append(managedColumns(), col("payload", "jsonb", true)), "no column"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, err := newTable("things", tt.columns)
			if err == nil || !strings.Contains(err.Error(), tt.want) {
				t.Fatalf("newTable() error = %v, want one mentioning %s", err, tt.want)
			}
		})
	}
}

func TestTable_ReadDefinition(t *testing.T) {
	table, err := newTable("orders", append(managedColumns(),
		col("status", "varchar", true), col("code", "varchar", false), col("note", "text", false)))
	if err != nil {
		t.Fatalf("newTable() error = %v", err)
	}

	table.readDefinition(`
    "id" UUID PRIMARY KEY,
    "status" VARCHAR(20) NOT NULL CHECK (status <> ''),
    code character varying ( 8 ) UNIQUE,
    "note" TEXT`)

	lengths := map[string]int{}
	for _, c := range table.fields {
		lengths[c.name] = c.maxLen
	}
	if lengths["status"] != 20 || lengths["code"] != 8 || lengths["note"] != 0 {
		t.Errorf("lengths = %v, want status 20, code 8, note unlimited", lengths)
	}
	if !slices.Equal(table.caveats, []string{"CHECK", "UNIQUE"}) {
		t.Errorf("caveats = %v, want CHECK and UNIQUE", table.caveats)
	}
}

func TestQuerySlots(t *testing.T) {
	table := &table{fields: []column{{name: "status"}, {name: "order"}}}

	got := querySlots(table)

	want := map[string]string{
		"columns":             `"status", "order"`,
		"insert_placeholders": "$1, $2, $3, $4, $5, $6",
		"update_assignments":  `"status" = $1, "order" = $2`,
		"update_updated_at":   "3",
		"update_id":           "4",
		"update_user_id":      "5",
	}
	for slot, value := range want {
		if got[slot] != value {
			t.Errorf("slot %s = %q, want %q", slot, got[slot], value)
		}
	}
}

func TestRequestField(t *testing.T) {
	text, number := kindOf("varchar"), kindOf("int4")
	tests := []struct {
		name string
		col  column
		want string
	}{
		{"required string", column{name: "status", goName: "Status", kind: text, maxLen: 20},
			"Status string `json:\"status\" binding:\"required,max=20\"`"},
		{"optional string with a limit", column{name: "code", goName: "Code", kind: text, nullable: true, maxLen: 8},
			"Code *string `json:\"code\" binding:\"omitempty,max=8\"`"},
		{"optional string", column{name: "note", goName: "Note", kind: text, nullable: true},
			"Note *string `json:\"note\"`"},
		// A pointer, so that 0 counts as sent.
		{"required number", column{name: "quantity", goName: "Quantity", kind: number},
			"Quantity *int32 `json:\"quantity\" binding:\"required\"`"},
		{"optional number", column{name: "rating", goName: "Rating", kind: number, nullable: true, comment: "Out of  five"},
			"Rating *int32 `json:\"rating\"` // Out of five"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := requestField(tt.col); got != tt.want {
				t.Errorf("requestField() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestSampleValue_FitsAShortVarchar(t *testing.T) {
	text := kindOf("varchar")
	tests := []struct {
		name string
		col  column
		want string
	}{
		{"room for the column's name", column{name: "status", kind: text, maxLen: 20}, `fmt.Sprintf("status %d", n)`},
		{"no limit", column{name: "note", kind: text}, `fmt.Sprintf("note %d", n)`},
		{"too short for the name", column{name: "currency", kind: text, maxLen: 3}, "fmt.Sprint(n)"},
		{"allows NULL", column{name: "note", kind: text, nullable: true}, `sql.NullString{String: fmt.Sprintf("note %d", n), Valid: true}`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := sampleValue(tt.col); got != tt.want {
				t.Errorf("sampleValue() = %s, want %s", got, tt.want)
			}
		})
	}
}

func TestFill(t *testing.T) {
	template := `type T struct {
	ID string
	{{fields}}
	Kind string // {{kind}}
}
// +if:nullable
func nullable() { {{later}} }
// +end:nullable
`
	tests := []struct {
		name     string
		slots    map[string]string
		nullable bool
		want     string
	}{
		{
			name:  "a slot on its own line takes the value's lines",
			slots: map[string]string{"fields": "A int\nB int", "kind": "x"},
			want:  "type T struct {\n\tID string\nA int\nB int\n\tKind string // x\n}\n",
		},
		{
			name:  "an empty slot leaves no line behind",
			slots: map[string]string{"fields": "", "kind": "x"},
			want:  "type T struct {\n\tID string\n\tKind string // x\n}\n",
		},
		{
			name:     "the nullable block stays for a table with such a column, and unknown slots wait",
			slots:    map[string]string{"fields": "A int", "kind": "x"},
			nullable: true,
			want:     "type T struct {\n\tID string\nA int\n\tKind string // x\n}\nfunc nullable() { {{later}} }\n",
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if got := fill(template, tt.slots, tt.nullable); got != tt.want {
				t.Errorf("fill() =\n%s\nwant\n%s", got, tt.want)
			}
		})
	}

	if left := unfilled("a {{later}} b"); !slices.Equal(left, []string{"{{later}}"}) {
		t.Errorf("unfilled() = %v, want the slot that is left", left)
	}
}

func TestReplacer_Article(t *testing.T) {
	tests := []struct {
		name domainNames
		want string
	}{
		{domainNames{name: "order", plural: "orders"}, "An order is an order of Orders (orders)."},
		{domainNames{name: "person", plural: "people"}, "A person is a person of People (people)."},
	}
	for _, tt := range tests {
		t.Run(tt.name.name, func(t *testing.T) {
			got := tt.name.replacer("004").Replace("A widget is a widget of Widgets (widgets).")
			if got != tt.want {
				t.Errorf("Replace() = %q, want %q", got, tt.want)
			}
		})
	}
}

func TestFormatted_DropsUnusedOptionalImports(t *testing.T) {
	source := "package p\n\nimport (\n\t\"database/sql\"\n\t\"fmt\"\n\t\"time\"\n)\n\nvar T time.Time\n"

	got, err := formatted("p.go", []byte(source))
	if err != nil {
		t.Fatalf("formatted() error = %v", err)
	}

	if strings.Contains(string(got), "database/sql") || strings.Contains(string(got), `"fmt"`) {
		t.Errorf("formatted() kept an import the file does not use:\n%s", got)
	}
	if !strings.Contains(string(got), `"time"`) {
		t.Errorf("formatted() dropped an import the file uses:\n%s", got)
	}
}
