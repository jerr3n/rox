package printer

import (
	"testing"

	"github.com/jerr3n/rox/ast"
)

// The main printer tests are round trips in parser/parser_test.go.
// Those tests need the parser, and the parser tests already have a tree printer for comparison.
func TestEmpty(t *testing.T) {
	cfg := Config{Indent: "\t"}
	if got := Printer(&ast.Block{}, cfg, nil); got != "" {
		t.Errorf("empty block: got %q, want \"\"", got)
	}
	if got := Printer(nil, cfg, nil); got != "" {
		t.Errorf("nil block: got %q, want \"\"", got)
	}
}
