// Command lintlimits enforces the size limits of AGENTS.md: function length,
// file length and nesting depth. gocyclo covers cyclomatic complexity.
package main

import (
	"fmt"
	"go/ast"
	"go/parser"
	"go/token"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
)

const (
	maxFuncLines = 60
	maxFileLines = 800
	maxNesting   = 4
)

func main() {
	if len(os.Args) > 2 || (len(os.Args) == 2 && strings.HasSuffix(os.Args[1], ".go")) {
		report(checkFiles(os.Args[1:]))
		return
	}
	root := "."
	if len(os.Args) > 1 {
		root = os.Args[1]
	}
	var problems []string
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() && (d.Name() == "vendor" || d.Name() == "testdata" || strings.HasPrefix(d.Name(), ".")) && path != root {
			return filepath.SkipDir
		}
		if d.IsDir() || !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		problems = append(problems, checkFile(path)...)
		return nil
	})
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(2)
	}
	report(problems)
}

func checkFiles(paths []string) []string {
	var out []string
	for _, p := range paths {
		if strings.HasSuffix(p, ".go") && !strings.HasSuffix(p, "_test.go") {
			out = append(out, checkFile(p)...)
		}
	}
	return out
}

func report(problems []string) {
	for _, p := range problems {
		fmt.Println(p)
	}
	if len(problems) > 0 {
		os.Exit(1)
	}
}

func checkFile(path string) []string {
	fset := token.NewFileSet()
	f, err := parser.ParseFile(fset, path, nil, 0)
	if err != nil {
		return []string{fmt.Sprintf("%s: parse: %v", path, err)}
	}
	var out []string
	if n := fset.File(f.Pos()).LineCount(); n > maxFileLines {
		out = append(out, fmt.Sprintf("%s: %d lines (max %d)", path, n, maxFileLines))
	}
	for _, decl := range f.Decls {
		fn, ok := decl.(*ast.FuncDecl)
		if !ok || fn.Body == nil {
			continue
		}
		lines := fset.Position(fn.End()).Line - fset.Position(fn.Pos()).Line + 1
		if lines > maxFuncLines && !isSwitchDispatch(fn) {
			out = append(out, fmt.Sprintf("%s: func %s has %d lines (max %d)", path, fn.Name.Name, lines, maxFuncLines))
		}
		if d := depth(fn.Body, 0); d > maxNesting {
			out = append(out, fmt.Sprintf("%s: func %s nests %d levels (max %d)", path, fn.Name.Name, d, maxNesting))
		}
	}
	return out
}

// isSwitchDispatch allows one long switch, the only exception AGENTS.md makes.
func isSwitchDispatch(fn *ast.FuncDecl) bool {
	n := 0
	for _, s := range fn.Body.List {
		switch s.(type) {
		case *ast.SwitchStmt, *ast.TypeSwitchStmt:
			n++
		}
	}
	return n == 1
}

func depth(n ast.Node, cur int) int {
	maxd := cur
	ast.Inspect(n, func(c ast.Node) bool {
		if c == n {
			return true
		}
		switch b := c.(type) {
		case *ast.BlockStmt:
			if d := depth(b, cur+1); d > maxd {
				maxd = d
			}
			return false
		case *ast.FuncLit:
			if d := depth(b.Body, 0); d > maxd {
				maxd = d
			}
			return false
		}
		return true
	})
	return maxd
}
