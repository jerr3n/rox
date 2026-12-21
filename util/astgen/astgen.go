// Package astgen has short constructors that make AST nodes by hand.
// Tests use them to write expected trees. The spans stay empty.
package astgen

import "github.com/jerr3n/rox/ast"

// Ident makes the identifier name.
func Ident(name string) *ast.Ident { return &ast.Ident{Name: name} }

// Num makes a number literal from its source text, for example "1" or "0xFF".
func Num(raw string) *ast.Number { return &ast.Number{Raw: raw} }

// Str makes a string literal with the decoded value v.
func Str(v string) *ast.String { return &ast.String{Value: v} }
