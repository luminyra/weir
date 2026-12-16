package weir

import (
	"go/parser"
	"go/token"
	"io/fs"
	"path/filepath"
	"slices"
	"strconv"
	"strings"
	"testing"
)

const module = "github.com/luminyra/weir/"

// TestLayers keeps the hexagon's dependencies pointing inward: a port
// reaches adapters only through the interfaces of the application and the
// domain, and those two reach neither ports nor adapters, directly or
// through another package of weir's; nor does personal mode's pool. Only
// the composition roots wire concrete adapters in. Test files may, to compose what they test.
func TestLayers(t *testing.T) {
	imports := internalImports(t, "../..")
	rules := []struct{ from, to string }{
		{"internal/port/", "internal/adapter/"},
		{"internal/application/", "internal/adapter/"},
		{"internal/application/", "internal/port/"},
		{"internal/domain/", "internal/adapter/"},
		{"internal/domain/", "internal/port/"},
		{"internal/domain/", "internal/application/"},
		{"internal/personal/", "internal/adapter/"},
	}
	checked := 0
	for _, pkg := range slices.Sorted(func(yield func(string) bool) {
		for p := range imports {
			if !yield(p) {
				return
			}
		}
	}) {
		for _, r := range rules {
			if !strings.HasPrefix(pkg, r.from) {
				continue
			}
			checked++
			if path, ok := reaches(imports, pkg, r.to); ok {
				t.Errorf("%s depends on %s: %s", pkg, r.to, strings.Join(path, " -> "))
			}
		}
	}
	if checked == 0 {
		t.Fatal("no package checked; the module was not found")
	}
}

// internalImports reads, from the non-test Go files under root, the
// packages of weir that each package of weir imports, by path from the
// module root.
func internalImports(t *testing.T, root string) map[string][]string {
	t.Helper()
	out := map[string][]string{}
	fset := token.NewFileSet()
	err := filepath.WalkDir(root, func(path string, d fs.DirEntry, err error) error {
		if err != nil {
			return err
		}
		if d.IsDir() {
			if name := d.Name(); path != root && (strings.HasPrefix(name, ".") || name == "testdata" || name == "node_modules") {
				return filepath.SkipDir
			}
			return nil
		}
		if !strings.HasSuffix(path, ".go") || strings.HasSuffix(path, "_test.go") {
			return nil
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ImportsOnly)
		if err != nil {
			return err
		}
		rel, err := filepath.Rel(root, filepath.Dir(path))
		if err != nil {
			return err
		}
		pkg := filepath.ToSlash(rel)
		if _, ok := out[pkg]; !ok {
			out[pkg] = nil
		}
		for _, spec := range f.Imports {
			p, err := strconv.Unquote(spec.Path.Value)
			if err != nil {
				return err
			}
			if dep, ok := strings.CutPrefix(p, module); ok && !slices.Contains(out[pkg], dep) {
				out[pkg] = append(out[pkg], dep)
			}
		}
		return nil
	})
	if err != nil {
		t.Fatal(err)
	}
	return out
}

// reaches reports whether pkg imports, directly or not, a package under
// prefix, and the import path that leads there.
func reaches(imports map[string][]string, pkg, prefix string) ([]string, bool) {
	seen := map[string]bool{pkg: true}
	var walk func(p string, path []string) ([]string, bool)
	walk = func(p string, path []string) ([]string, bool) {
		for _, dep := range imports[p] {
			next := append(slices.Clip(path), dep)
			if strings.HasPrefix(dep+"/", prefix) {
				return next, true
			}
			if seen[dep] {
				continue
			}
			seen[dep] = true
			if found, ok := walk(dep, next); ok {
				return found, true
			}
		}
		return nil, false
	}
	return walk(pkg, []string{pkg})
}
