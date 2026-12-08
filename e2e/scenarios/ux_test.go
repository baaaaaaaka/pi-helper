package scenarios

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"os"
	"regexp"
	"sort"
	"strconv"
	"strings"
	"testing"
)

const (
	uxPath           = "../../docs/UX-DIFF.md"
	strictEnv        = "PIH_CATALOG_STRICT"
	maxScenarioFiles = 256
)

type declaration struct {
	path, test string
	ux         []string
	skipGolden bool
}

func TestUXCatalog(t *testing.T) {
	doc, err := readDocument(uxPath)
	testOK(t, err)
	entries, err := uxEntries(doc)
	testOK(t, err)
	claims := integrationClaims(t)
	for _, d := range declarations(t) {
		for _, id := range d.ux {
			claims[id] = append(claims[id], d.test)
		}
	}
	for id, tests := range claims {
		if _, exists := entries[id]; !exists {
			t.Errorf("%s cite unknown UX item %s", strings.Join(tests, ", "), id)
		}
	}
	var missing []string
	for id, label := range entries {
		if len(claims[id]) == 0 {
			missing = append(missing, label)
		}
	}
	coverageResult(t, "UX-DIFF entries", missing, len(entries))
}

func TestFrozenScenarioInventory(t *testing.T) {
	m := readManifest(t)
	readApprovals(t, m)
	withdrawn := readWithdrawals(t, m)
	seen := make(map[string]struct{})
	for _, d := range declarations(t) {
		if _, ok := withdrawn[d.path]; ok {
			t.Errorf("%s registers withdrawn scenario %s", d.test, d.path)
		}
		_, frozen := m[d.path]
		if d.skipGolden == frozen {
			t.Errorf("%s golden registration disagrees with MANIFEST for %s", d.test, d.path)
		}
		if _, registered := seen[d.path]; registered {
			t.Errorf("%s registers %s twice", d.test, d.path)
		}
		seen[d.path] = struct{}{}
	}
	var missing []string
	total := 0
	for _, path := range m.Goldens() {
		if _, ok := withdrawn[path]; scenarioGolden(path) && !ok {
			total++
			if _, ok := seen[path]; !ok {
				missing = append(missing, path)
			}
		}
	}
	coverageResult(t, "frozen cxp scenarios", missing, total)
}

func coverageResult(t *testing.T, name string, missing []string, total int) {
	t.Helper()
	if total == 0 {
		t.Fatalf("no %s found", name)
	}
	if len(missing) == 0 {
		return
	}
	sort.Strings(missing)
	msg := fmt.Sprintf("%s: %d/%d unmapped\n%s", name, len(missing), total, strings.Join(missing, "\n"))
	if os.Getenv(strictEnv) == "1" {
		t.Error(msg)
		return
	}
	t.Log(msg)
}

func uxEntries(doc string) (map[string]string, error) {
	id := regexp.MustCompile(`^### ([A-Z][0-9]+) `)
	app := regexp.MustCompile(`^- \*\*([^*]+)\*\*：`)
	found := make(map[string]string)
	appendix := false
	for _, line := range strings.Split(doc, "\n") {
		if strings.HasPrefix(line, "## ") || strings.HasPrefix(line, "# ") {
			appendix = strings.HasPrefix(line, "## 附录 A：")
		}
		key := ""
		if m := id.FindStringSubmatch(line); m != nil {
			key = m[1]
		}
		if m := app.FindStringSubmatch(line); appendix && m != nil {
			key = "附录A/" + m[1]
		}
		if key == "" {
			continue
		}
		if _, exists := found[key]; exists {
			return nil, fmt.Errorf("duplicate UX-DIFF item %s", key)
		}
		found[key] = key
	}
	return found, nil
}

func declarations(t *testing.T) []declaration {
	t.Helper()
	dir, err := os.Open(".")
	testOK(t, err)
	files, err := dir.ReadDir(maxScenarioFiles)
	closeErr := dir.Close()
	testOK(t, closeErr)
	testOK(t, err)
	if len(files) == maxScenarioFiles {
		t.Fatal("scenario file limit reached")
	}
	fset := token.NewFileSet()
	var out []declaration
	for _, file := range files {
		if file.IsDir() || !strings.HasSuffix(file.Name(), "_test.go") {
			continue
		}
		source, err := readDocument(file.Name())
		testOK(t, err)
		parsed, err := parser.ParseFile(fset, file.Name(), source, 0)
		testOK(t, err)
		out = append(out, scenarioTests(t, parsed)...)
	}
	if len(out) == 0 {
		t.Fatal("no runnable scenario declarations")
	}
	return out
}

func scenarioTests(t *testing.T, file *ast.File) []declaration {
	t.Helper()
	var out []declaration
	for _, node := range file.Decls {
		fn, ok := node.(*ast.FuncDecl)
		if !ok || fn.Recv != nil || !strings.HasPrefix(fn.Name.Name, "Test") {
			continue
		}
		ast.Inspect(fn.Body, func(n ast.Node) bool {
			call, ok := n.(*ast.CallExpr)
			if !ok {
				return true
			}
			name, ok := call.Fun.(*ast.Ident)
			if !ok || name.Name != "newScenario" {
				return true
			}
			out = append(out, scenarioDeclaration(t, fn.Name.Name, call.Args))
			return false
		})
	}
	return out
}

func scenarioDeclaration(t *testing.T, test string, args []ast.Expr) declaration {
	t.Helper()
	if len(args) != 4 {
		t.Fatalf("%s newScenario call must name family, id and options", test)
	}
	family, id := stringLiteral(args[1]), stringLiteral(args[2])
	if family == "" || id == "" {
		t.Fatalf("%s must use literal family and scenario IDs", test)
	}
	d := declaration{test: test, path: goldenPath(family, id)}
	ast.Inspect(args[3], func(n ast.Node) bool {
		field, ok := n.(*ast.KeyValueExpr)
		if !ok {
			return true
		}
		name, ok := field.Key.(*ast.Ident)
		if !ok {
			return true
		}
		switch name.Name {
		case "Skip":
			d.skipGolden = stringLiteral(field.Value) != ""
		case "Guarantees":
			if list, ok := field.Value.(*ast.CompositeLit); ok {
				for _, x := range list.Elts {
					if id, ok := strings.CutPrefix(stringLiteral(x), "UX:"); ok {
						d.ux = append(d.ux, id)
					}
				}
			}
			return false
		}
		return true
	})
	return d
}

func stringLiteral(expr ast.Expr) string {
	if lit, ok := expr.(*ast.BasicLit); ok && lit.Kind == token.STRING {
		if text, err := strconv.Unquote(lit.Value); err == nil {
			return text
		}
	}
	return ""
}
