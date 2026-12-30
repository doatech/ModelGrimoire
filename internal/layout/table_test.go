package layout

import (
	"go/ast"
	"go/parser"
	"go/token"
	"strconv"
	"testing"
)

// A kind is a constant and a row of the table. The constants are read from
// the source, so one added without a row fails here, not on the running app.
func TestEveryKindConstantHasOneRow(t *testing.T) {
	f, err := parser.ParseFile(token.NewFileSet(), "layout.go", nil, 0)
	if err != nil {
		t.Fatal(err)
	}
	var consts []Kind
	ast.Inspect(f, func(n ast.Node) bool {
		spec, ok := n.(*ast.ValueSpec)
		if !ok {
			return true
		}
		if id, ok := spec.Type.(*ast.Ident); !ok || id.Name != "Kind" {
			return true
		}
		for _, v := range spec.Values {
			s, err := strconv.Unquote(v.(*ast.BasicLit).Value)
			if err != nil {
				t.Fatal(err)
			}
			consts = append(consts, Kind(s))
		}
		return true
	})
	if len(consts) < 18 {
		t.Fatalf("read %d kind constants from layout.go: %v", len(consts), consts)
	}
	rows := map[Kind]int{}
	for _, k := range kinds {
		rows[k.Kind]++
		if k.Label == "" || k.Comfy == "" || k.Forge == "" {
			t.Errorf("a row with a blank: %+v", k)
		}
	}
	for _, c := range consts {
		if rows[c] != 1 {
			t.Errorf("%s has %d rows in the table, want 1", c, rows[c])
		}
		delete(rows, c)
	}
	for k, n := range rows {
		t.Errorf("the table has %d row(s) for %q, which no constant names", n, k)
	}
}
