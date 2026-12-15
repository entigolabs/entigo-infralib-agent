package docs

import (
	"errors"
	"go/ast"
	"go/parser"
	"go/token"
	"path/filepath"
	"runtime"
	"strings"
)

// modelComments returns the doc comments of the model package struct fields, keyed by "<TypeName>.<FieldName>".
// The model sources are found relative to this file, so the generator must run from a source checkout.
func modelComments() (map[string]string, error) {
	_, file, _, ok := runtime.Caller(0)
	if !ok {
		return nil, errors.New("failed to find the docs package source path")
	}
	paths, err := filepath.Glob(filepath.Join(filepath.Dir(file), "..", "model", "*.go"))
	if err != nil {
		return nil, err
	}
	if len(paths) == 0 {
		return nil, errors.New("model package sources not found, run the generator from a source checkout")
	}
	comments := make(map[string]string)
	fset := token.NewFileSet()
	for _, path := range paths {
		if strings.HasSuffix(path, "_test.go") {
			continue
		}
		f, err := parser.ParseFile(fset, path, nil, parser.ParseComments)
		if err != nil {
			return nil, err
		}
		ast.Inspect(f, func(node ast.Node) bool {
			spec, ok := node.(*ast.TypeSpec)
			if !ok {
				return true
			}
			st, ok := spec.Type.(*ast.StructType)
			if !ok {
				return false
			}
			for _, field := range st.Fields.List {
				for _, name := range field.Names {
					comments[spec.Name.Name+"."+name.Name] = field.Doc.Text()
				}
			}
			return false
		})
	}
	return comments, nil
}
