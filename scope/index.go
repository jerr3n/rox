package scope

import (
	"fmt"

	"github.com/jerr3n/rox/ast"
)

// Index holds the resolve info of a file and the names that are in use.
// Passes that rename symbols or make new names use it.
// A name is in use when a symbol in the file has it, or when a pass took it after NewIndex.
//
// An Index is not correct after the tree changes. Make a new Index for each round.
type Index struct {
	Info   *Info
	byName map[string][]*Symbol
	taken  map[string]bool
}

// NewIndex resolves block and indexes its symbols by name.
func NewIndex(block *ast.Block) *Index {
	info := Resolve(block)
	byName := map[string][]*Symbol{}
	taken := map[string]bool{}
	seen := map[*Symbol]bool{}

	for _, v := range info.Symbols {
		_, ok := seen[v]
		if !ok {
			seen[v] = true
			byName[v.Name] = append(byName[v.Name], v)
		}
	}
	for _, v := range info.Globals {
		_, ok := seen[v]
		if !ok {
			seen[v] = true
			byName[v.Name] = append(byName[v.Name], v)
		}
	}
	return &Index{
		Info:   info,
		byName: byName,
		taken:  taken,
	}
}

// IsFree reports whether name is safe to use.
// No pass took name, and each symbol that has name is in allowed.
func (ix *Index) IsFree(name string, allowed map[*Symbol]bool) bool {
	if ix.taken[name] {
		return false
	}
	for _, s := range ix.byName[name] {
		if !allowed[s] {
			return false
		}
	}
	return true
}

// Take marks name as used, so IsFree and FreshName do not give it again.
func (ix *Index) Take(name string) {
	ix.taken[name] = true
}

// FreshName returns base if it is free.
// If not, it returns the first free name of base_2, base_3, and so on.
// FreshName takes the name that it returns.
func (ix *Index) FreshName(base string) string {
	if ix.IsFree(base, nil) {
		ix.Take(base)
		return base
	}
	count := 2
	candidate := fmt.Sprintf("%s_%d", base, count)
	for !ix.IsFree(candidate, nil) {
		count++
		candidate = fmt.Sprintf("%s_%d", base, count)
	}
	ix.Take(candidate)
	return candidate
}
