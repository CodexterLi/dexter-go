package main

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
)

// domainNames are the forms of a domain's name the templates use.
type domainNames struct {
	name   string // order
	plural string // orders: the table, the routes
}

// title upper-cases the first letter: the exported form of a name.
func title(s string) string {
	return strings.ToUpper(s[:1]) + s[1:]
}

// replacer turns the template's "widget" into the domain. Longer forms come
// first: at each position the first matching pair wins.
func (n domainNames) replacer(migration string) *strings.Replacer {
	// "a widget" reads "an order" for a name that starts with a vowel.
	article, Article := "a ", "A "
	if strings.ContainsRune("aeiou", rune(n.name[0])) {
		article, Article = "an ", "An "
	}
	return strings.NewReplacer(
		"a widget", article+n.name,
		"A widget", Article+n.name,
		"Widgets", title(n.plural),
		"widgets", n.plural,
		"Widget", title(n.name),
		"widget", n.name,
		"NNN", migration,
	)
}

var validName = regexp.MustCompile(`^[a-z][a-z0-9]*$`)

// reservedNames cannot name a domain: Go keywords and predeclared names that
// would not compile as a package or a variable, and the placeholder itself.
var reservedNames = []string{
	"break", "case", "chan", "const", "continue", "default", "defer", "else", "fallthrough", "for", "func", "go", "goto",
	"if", "import", "interface", "map", "package", "range", "return", "select", "struct", "switch", "type", "var",
	"any", "bool", "byte", "error", "int", "string", "nil", "true", "false", "len", "cap", "new", "make", "min", "max",
	"common", "handler", "router", "middleware", "db", "widget",
}

func parseNames(args []string) (domainNames, error) {
	if len(args) < 1 || len(args) > 2 {
		return domainNames{}, errors.New("usage: make new-domain <name> [plural]   e.g. make new-domain order")
	}
	names := domainNames{name: args[0], plural: pluralOf(args[0])}
	if len(args) == 2 {
		names.plural = args[1]
	}
	for _, name := range []string{names.name, names.plural} {
		if !validName.MatchString(name) {
			return domainNames{}, fmt.Errorf("%q is not a usable name: lower-case letters and digits, starting with a letter", name)
		}
	}
	if slices.Contains(reservedNames, names.name) {
		return domainNames{}, fmt.Errorf("%q cannot name a domain: it is reserved", names.name)
	}
	if names.name == names.plural {
		return domainNames{}, fmt.Errorf("the plural must differ from the name; pass it explicitly: make new-domain %s <plural>", names.name)
	}
	return names, nil
}

// pluralOf guesses the English plural; pass the plural when it guesses wrong.
func pluralOf(name string) string {
	switch {
	case strings.HasSuffix(name, "s"), strings.HasSuffix(name, "x"), strings.HasSuffix(name, "ch"), strings.HasSuffix(name, "sh"):
		return name + "es"
	case strings.HasSuffix(name, "y") && len(name) > 1 && !strings.ContainsRune("aeiou", rune(name[len(name)-2])):
		return name[:len(name)-1] + "ies"
	}
	return name + "s"
}
