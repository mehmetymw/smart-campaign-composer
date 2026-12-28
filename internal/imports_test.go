package internal_test

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

// allowedImports is the table in architecture section 2.
var allowedImports = map[string][]string{
	"domain":       {},
	"app":          {"domain"},
	"postgres":     {"app", "domain"},
	"llm":          {"app", "domain"},
	"provider":     {"app", "domain"},
	"httpapi":      {"app", "domain"},
	"mockprovider": {},
	"openfiles":    {},
	"eval":         {"app", "domain"},
}

// postgrestest only helps tests, so the table does not list it.
const testHelper = "postgres/postgrestest"

func TestPackageImports(t *testing.T) {
	const internalPrefix = "smart-campaign-composer/internal/"
	checked := map[string]bool{}

	err := filepath.WalkDir(".", func(file string, entry fs.DirEntry, err error) error {
		if err != nil || entry.IsDir() || !strings.HasSuffix(file, ".go") || strings.HasSuffix(file, "_test.go") {
			return err
		}
		file = filepath.ToSlash(file)
		pkg := path.Dir(file)
		if pkg == testHelper {
			return nil
		}
		allowed, listed := allowedImports[pkg]
		if !listed {
			t.Errorf("%s: package %s is not in the table", file, pkg)
			return nil
		}
		checked[pkg] = true

		parsed, err := parser.ParseFile(token.NewFileSet(), file, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		for _, spec := range parsed.Imports {
			imported, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if name, internal := strings.CutPrefix(imported, internalPrefix); internal {
				if !slices.Contains(allowed, name) {
					t.Errorf("%s: %s must not import %s", file, pkg, name)
				}
			} else if (pkg == "domain" || pkg == "app") && isInfrastructure(imported) {
				t.Errorf("%s: %s must not import %s", file, pkg, imported)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	for _, pkg := range []string{"domain", "app", "postgres", "llm", "provider", "httpapi", "mockprovider", "openfiles", "eval"} {
		if !checked[pkg] {
			t.Errorf("no file of %s was checked", pkg)
		}
	}
}

// isInfrastructure reports whether the package talks to a database or the network.
// Every third-party package counts, its path starts with a domain name such as github.com.
func isInfrastructure(imported string) bool {
	first, _, _ := strings.Cut(imported, "/")
	return first == "net" || first == "database" || strings.Contains(first, ".")
}
