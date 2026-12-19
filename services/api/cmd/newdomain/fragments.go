package main

import (
	"fmt"
	"regexp"
	"strconv"
	"strings"
)

// The templates carry {{slot}} placeholders where the code depends on the
// table's columns. This file writes what goes there.

// querySlots are the placeholders of the sqlc queries. They need only the
// column names, so they are known before sqlc has run.
func querySlots(t *table) map[string]string {
	columns := make([]string, len(t.fields))
	assignments := make([]string, len(t.fields))
	for i, c := range t.fields {
		// Quoted, so a column called "order" or "user" is still a column.
		columns[i] = strconv.Quote(c.name)
		assignments[i] = fmt.Sprintf("%s = $%d", strconv.Quote(c.name), i+1)
	}
	// id, user_id, the fields, created_at, updated_at.
	placeholders := make([]string, len(t.fields)+4)
	for i := range placeholders {
		placeholders[i] = "$" + strconv.Itoa(i+1)
	}
	n := len(t.fields)
	return map[string]string{
		"columns":             strings.Join(columns, ", "),
		"insert_placeholders": strings.Join(placeholders, ", "),
		"update_assignments":  strings.Join(assignments, ", "),
		"update_updated_at":   strconv.Itoa(n + 1),
		"update_id":           strconv.Itoa(n + 2),
		"update_user_id":      strconv.Itoa(n + 3),
	}
}

// codeSlots are the placeholders of everything else. They use the field names
// sqlc chose, so they are written after sqlc has run.
func codeSlots(t *table, names domainNames, out *sqlcOutput) map[string]string {
	listRow := "row"
	if out.listRowType != out.rowType {
		// Both queries select the same columns, so their row types convert.
		listRow = "db." + out.rowType + "(row)"
	}
	slots := map[string]string{
		"row_type": out.rowType,
		"list_row": listRow,

		"entity_fields":       lines(t, entityField),
		"params_fields":       lines(t, paramsField),
		"domain_fields":       lines(t, domainField),
		"input_struct_fields": lines(t, inputStructField),
		"apply_lines":         lines(t, func(c column) string { return fmt.Sprintf("item.%s = in.%s", c.goName, c.goName) }),
		"input_of_fields":     lines(t, func(c column) string { return fmt.Sprintf("%s: item.%s,", c.goName, c.goName) }),
		"sample_fields":       lines(t, sampleField),
		"same_fields":         sameFields(t),
		"clear_nullable":      nullableLines(t, func(c column) string { return fmt.Sprintf("item.%s = %s{}", c.goName, c.kind.nullType) }),
		"any_nullable_valid":  anyNullableValid(t),

		"request_fields":  lines(t, requestField),
		"input_body":      inputBody(t, names),
		"response_fields": lines(t, responseField),
		"response_body":   responseBody(t),

		"request_required":    requestRequired(t),
		"request_properties":  properties(t, true),
		"response_required":   responseRequired(t),
		"response_properties": properties(t, false),
	}
	return slots
}

// lines writes one line per field; a field the callback returns nothing for
// gets none.
func lines(t *table, line func(column) string) string {
	var out []string
	for _, c := range t.fields {
		if written := line(c); written != "" {
			out = append(out, written)
		}
	}
	return strings.Join(out, "\n")
}

// nullableLines writes one line per field that allows NULL.
func nullableLines(t *table, line func(column) string) string {
	var out []string
	for _, c := range t.fields {
		if c.nullable {
			out = append(out, line(c))
		}
	}
	return strings.Join(out, "\n")
}

func hasNullable(t *table) bool {
	for _, c := range t.fields {
		if c.nullable {
			return true
		}
	}
	return false
}

// trailingComment is the column's comment as a Go line comment, or nothing.
func trailingComment(c column) string {
	if c.comment == "" {
		return ""
	}
	return " // " + strings.Join(strings.Fields(c.comment), " ")
}

// ---- domain and application ----

func entityField(c column) string {
	return c.goName + " " + c.goType() + trailingComment(c)
}

func inputStructField(c column) string {
	return c.goName + " " + c.goType()
}

// ---- repository ----

// paramsField fills a field of sqlc's parameters from the entity.
func paramsField(c column) string {
	value := "item." + c.goName
	switch {
	case c.isTime() && c.nullable:
		value = "nullTimeToPgTimestamptz(" + value + ")"
	case c.isTime():
		value = "toPgTimestamptz(" + value + ")"
	case c.nullable:
		value = fmt.Sprintf("%s{%s: item.%s.%s, Valid: item.%s.Valid}", c.kind.pgType, c.kind.value, c.goName, c.kind.value, c.goName)
	}
	return c.goName + ": " + value + ","
}

// domainField fills a field of the entity from sqlc's row.
func domainField(c column) string {
	value := "row." + c.goName
	switch {
	case c.isTime() && c.nullable:
		value = "pgTimestamptzToNullTime(" + value + ")"
	case c.isTime():
		value += ".Time"
	case c.nullable:
		value = fmt.Sprintf("%s{%s: row.%s.%s, Valid: row.%s.Valid}", c.kind.nullType, c.kind.value, c.goName, c.kind.value, c.goName)
	}
	return c.goName + ": " + value + ","
}

// ---- tests ----

// sampleValue is a Go expression in n for a made-up value of the column.
func sampleValue(c column) string {
	value := c.kind.sample
	if c.isText() {
		// "<column> <n>", or just the number where a varchar is too short for that.
		value = fmt.Sprintf(`fmt.Sprintf("%s %%d", n)`, strings.ReplaceAll(c.name, "_", " "))
		if c.maxLen > 0 && len(c.name)+2 > c.maxLen {
			value = "fmt.Sprint(n)"
		}
	}
	if c.nullable {
		return fmt.Sprintf("%s{%s: %s, Valid: true}", c.kind.nullType, c.kind.value, value)
	}
	return value
}

func sampleField(c column) string {
	return c.goName + ": " + sampleValue(c) + ","
}

// sameFields compares two entities a and b field by field. Timestamps are
// compared as instants: the database returns them in its own location.
func sameFields(t *table) string {
	out := make([]string, len(t.fields))
	for i, c := range t.fields {
		switch {
		case c.isTime() && c.nullable:
			out[i] = fmt.Sprintf("a.%s.Valid == b.%s.Valid && a.%s.Time.Equal(b.%s.Time)", c.goName, c.goName, c.goName, c.goName)
		case c.isTime():
			out[i] = fmt.Sprintf("a.%s.Equal(b.%s)", c.goName, c.goName)
		default:
			out[i] = fmt.Sprintf("a.%s == b.%s", c.goName, c.goName)
		}
	}
	return strings.Join(out, " &&\n")
}

func anyNullableValid(t *table) string {
	var out []string
	for _, c := range t.fields {
		if c.nullable {
			out = append(out, "got."+c.goName+".Valid")
		}
	}
	return strings.Join(out, " || ")
}

// ---- DTOs ----

// requestField is a field of the request body. A column that is NOT NULL must
// be sent: a string must be non-empty, anything else is a pointer so that 0
// and false count as sent. A column that allows NULL may be left out.
func requestField(c column) string {
	goType, rules := "*"+c.kind.goType, []string(nil)
	switch {
	case !c.nullable && c.isText():
		goType, rules = "string", append(rules, "required")
	case !c.nullable:
		rules = append(rules, "required")
	}
	if c.maxLen > 0 {
		if c.nullable {
			rules = append(rules, "omitempty")
		}
		rules = append(rules, "max="+strconv.Itoa(c.maxLen))
	}
	tag := fmt.Sprintf(`json:"%s"`, c.name)
	if len(rules) > 0 {
		tag += fmt.Sprintf(` binding:"%s"`, strings.Join(rules, ","))
	}
	return fmt.Sprintf("%s %s `%s`%s", c.goName, goType, tag, trailingComment(c))
}

// inputBody is the body of the request's Input method.
func inputBody(t *table, names domainNames) string {
	literal := names.name + "App.Input{\n" + lines(t, func(c column) string {
		switch {
		case c.nullable:
			return "" // set below, when the request carries a value
		case c.isText():
			return fmt.Sprintf("%s: r.%s,", c.goName, c.goName)
		}
		return fmt.Sprintf("%s: *r.%s,", c.goName, c.goName)
	}) + "\n}"
	if !hasNullable(t) {
		return "return " + literal
	}
	return "in := " + literal + "\n" + nullableLines(t, func(c column) string {
		return fmt.Sprintf("if r.%s != nil {\nin.%s = %s{%s: *r.%s, Valid: true}\n}", c.goName, c.goName, c.kind.nullType, c.kind.value, c.goName)
	}) + "\nreturn in"
}

// responseField is a field of the response. A column that allows NULL is left
// out of the response when it has no value, never sent as null.
func responseField(c column) string {
	if c.nullable {
		return fmt.Sprintf("%s *%s `json:\"%s,omitempty\"`%s", c.goName, c.kind.goType, c.name, trailingComment(c))
	}
	return fmt.Sprintf("%s %s `json:\"%s\"`%s", c.goName, c.kind.goType, c.name, trailingComment(c))
}

// responseBody is the body of ToResponse.
func responseBody(t *table) string {
	literal := "&Response{\nID: item.ID.String(),\n" + lines(t, func(c column) string {
		if c.nullable {
			return ""
		}
		return fmt.Sprintf("%s: item.%s,", c.goName, c.goName)
	}) + "\nCreatedAt: item.CreatedAt,\nUpdatedAt: item.UpdatedAt,\n}"
	if !hasNullable(t) {
		return "return " + literal
	}
	return "resp := " + literal + "\n" + nullableLines(t, func(c column) string {
		return fmt.Sprintf("if item.%s.Valid {\nresp.%s = &item.%s.%s\n}", c.goName, c.goName, c.goName, c.kind.value)
	}) + "\nreturn resp"
}

// ---- OpenAPI ----

// The schema snippets are indented as they sit under a schema's name.
const (
	schemaIndent   = "  "
	propertyIndent = "    "
	keyIndent      = "      "
)

// requestRequired is the "required" line of the request schemas, or nothing
// when every field may be left out.
func requestRequired(t *table) string {
	var required []string
	for _, c := range t.fields {
		if !c.nullable {
			required = append(required, c.name)
		}
	}
	if len(required) == 0 {
		return ""
	}
	return schemaIndent + "required: [" + strings.Join(required, ", ") + "]"
}

// responseRequired lists the fields a response always carries, each followed
// by ", ": the template puts them between id and the timestamps.
func responseRequired(t *table) string {
	var b strings.Builder
	for _, c := range t.fields {
		if !c.nullable {
			b.WriteString(c.name + ", ")
		}
	}
	return b.String()
}

// properties writes the fields as OpenAPI properties.
func properties(t *table, request bool) string {
	var b strings.Builder
	for _, c := range t.fields {
		b.WriteString(propertyIndent + c.name + ":\n")
		for _, line := range c.kind.openapi {
			b.WriteString(keyIndent + line + "\n")
		}
		if request && c.isText() && !c.nullable {
			b.WriteString(keyIndent + "minLength: 1\n")
		}
		if c.isText() && c.maxLen > 0 {
			b.WriteString(keyIndent + "maxLength: " + strconv.Itoa(c.maxLen) + "\n")
		}
		if c.comment != "" {
			b.WriteString(keyIndent + "description: " + strconv.Quote(strings.Join(strings.Fields(c.comment), " ")) + "\n")
		}
	}
	return strings.TrimSuffix(b.String(), "\n")
}

// ---- filling a template ----

var (
	// A slot alone on its line: the line is the slot's value, or goes away
	// with it. A slot inside a line is replaced in place.
	slotLine      = regexp.MustCompile(`(?m)^[ \t]*\{\{([a-z_]+)\}\}[ \t]*\n`)
	slot          = regexp.MustCompile(`\{\{([a-z_]+)\}\}`)
	nullableBlock = regexp.MustCompile(`(?ms)^[ \t]*// \+if:nullable\n(.*?)^[ \t]*// \+end:nullable\n`)
)

// fill puts the slots into a template. A "+if:nullable" block stays only when
// the table has a column that allows NULL. A slot the caller did not provide
// is left as it is, to be filled by a later pass.
func fill(text string, slots map[string]string, nullable bool) string {
	text = nullableBlock.ReplaceAllStringFunc(text, func(block string) string {
		if !nullable {
			return ""
		}
		return nullableBlock.FindStringSubmatch(block)[1]
	})
	text = slotLine.ReplaceAllStringFunc(text, func(found string) string {
		value, ok := slots[slotLine.FindStringSubmatch(found)[1]]
		switch {
		case !ok:
			return found
		case value == "":
			return ""
		}
		return value + "\n"
	})
	return slot.ReplaceAllStringFunc(text, func(found string) string {
		if value, ok := slots[slot.FindStringSubmatch(found)[1]]; ok {
			return value
		}
		return found
	})
}

// unfilled returns the slots still in a text: a template asks for something
// the generator does not write.
func unfilled(text string) []string {
	return slot.FindAllString(text, -1)
}
