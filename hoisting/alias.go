package hoisting

import (
	"cmp"
	"slices"
	"strings"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/scope"
)

// alias matches the statement "local x = y", where y is a declared variable.
// The code must not assign x or y after the declaration.
// alias returns the symbols of x and y.
func alias(stmt ast.Stmt, info *scope.Info) (x, y *scope.Symbol, ok bool) {
	local, localOk := stmt.(*ast.Local)
	if !localOk || len(local.Names) != 1 || len(local.Values) != 1 {
		return nil, nil, false
	}
	id, idOk := local.Values[0].(*ast.Ident)
	if !idOk {
		return nil, nil, false
	}
	x = info.Symbols[local.Names[0].Name]
	y = info.Symbols[id]
	if (x == nil || y == nil) || y.Decl == nil || (len(x.Writes) > 0 || len(y.Writes) > 0) {
		return nil, nil, false
	}
	ok = true
	return
}

// chooseName selects one name for all symbols in group and takes it in ix.
// It tries the names of the symbols in this order:
//   - names that do not start with "__mod_"
//   - names that more symbols in the group use
//   - alphabetical order
//
// It returns false when no name is free for the full group.
func chooseName(ix *scope.Index, group map[*scope.Symbol]bool) (string, bool) {
	counts := map[string]int{}
	for s := range group {
		counts[s.Name]++
	}
	candidates := []string{}
	for k := range counts {
		candidates = append(candidates, k)
	}

	slices.SortFunc(candidates, func(a, b string) int {
		return cmp.Or(
			cmp.Compare(modRank(a), modRank(b)),
			cmp.Compare(counts[b], counts[a]),
			cmp.Compare(a, b),
		)
	})
	for _, c := range candidates {
		if ix.IsFree(c, group) {
			ix.Take(c)
			return c, true
		}
	}
	return "", false
}

// modRank returns 1 for a name that the bundler made, and 0 for other names.
func modRank(name string) int {
	if strings.HasPrefix(name, "__mod_") {
		return 1
	}
	return 0
}

// inlineOnce does one round of InlineAliases.
// It groups each alias x with its source y.
// It then gives all symbols in a group the same name and deletes the alias statements.
// It reports whether it deleted a statement.
func inlineOnce(block *ast.Block) bool {
	ix := scope.NewIndex(block)
	type found struct {
		stmt ast.Stmt
		x, y *scope.Symbol
	}
	var aliases []found
	ast.Inspect(block, func(node ast.Node) bool {
		if stmt, ok := node.(ast.Stmt); ok {
			if x, y, ok := alias(stmt, ix.Info); ok {
				aliases = append(aliases, found{
					stmt: stmt,
					x:    x,
					y:    y,
				})
			}
		}
		return true
	})

	isX := map[*scope.Symbol]bool{}
	groups := map[*scope.Symbol]map[*scope.Symbol]bool{}
	stmts := map[*scope.Symbol][]ast.Stmt{}
	var order []*scope.Symbol
	for _, a := range aliases {
		isX[a.x] = true
		if groups[a.y] == nil {
			groups[a.y] = map[*scope.Symbol]bool{a.y: true}
			order = append(order, a.y)
		}
		groups[a.y][a.x] = true
		stmts[a.y] = append(stmts[a.y], a.stmt)
	}

	del := map[ast.Stmt]bool{}
	for _, y := range order {
		// y is itself an alias. A later round processes this group.
		if isX[y] {
			continue
		}
		name, ok := chooseName(ix, groups[y])
		if !ok {
			continue
		}
		for s := range groups[y] {
			s.Rename(name)
		}
		for _, st := range stmts[y] {
			del[st] = true
		}
	}

	ast.RewriteBlock(block, nil, func(stmt ast.Stmt) []ast.Stmt {
		if del[stmt] {
			return nil
		}
		return []ast.Stmt{stmt}
	})
	return len(del) > 0
}

// InlineAliases removes "local x = y" statements and renames x to the name of y.
// It repeats until a round changes nothing.
// After the rename, each use of x refers to y.
func InlineAliases(block *ast.Block) *ast.Block {
	for inlineOnce(block) {
	}
	return block
}
