package xfile

import (
	"fmt"
	"strings"

	"github.com/jerr3n/rox/ast"
)

// dumper writes instances as "ClassName Name", one on each line.
// It indents each child below its parent, and writes the Luau file of the instance, if any, on the right:
//
//	DataModel demo
//	  ReplicatedStorage ReplicatedStorage
//	    Folder Shared
//	      ModuleScript Signal  src/shared/Signal.luau
//
// A require shows its result, and then the tree of its argument from ast.Dump.
// Thus an unresolved require shows the form that Resolve could not resolve:
//
//	Require → ReplicatedStorage.Shared.Signal  src/shared/Signal.luau
//	  Field .Signal
//	    ...
type dumper struct {
	b strings.Builder
}

// Dump returns the text tree of v.
// v can be a *Project, an *Instance and all instances below it, a Require, a []Require,
// a *File, or a []*File from Follow.
func Dump(v any) string {
	var p dumper
	switch v := v.(type) {
	case *Project:
		if v == nil {
			p.line(0, "<nil project>")
			break
		}
		p.instance(v.Root, 0)
	case *Instance:
		p.instance(v, 0)
	case Require:
		p.require(v, 0)
	case []Require:
		if len(v) == 0 {
			p.line(0, "<no requires>")
		}
		for _, r := range v {
			p.require(r, 0)
		}
	case *File:
		p.file(v, 0)
	case []*File:
		for _, f := range v {
			p.file(f, 0)
		}
	case nil:
		p.line(0, "<nil>")
	default:
		p.line(0, "<can't dump %T>", v)
	}
	return p.b.String()
}

// line writes one indented line.
func (p *dumper) line(depth int, format string, args ...any) {
	p.b.WriteString(strings.Repeat("  ", depth))
	fmt.Fprintf(&p.b, format, args...)
	p.b.WriteByte('\n')
}

// sourceSuffix returns "  path" for an instance with a Luau file, and "" for other instances.
func sourceSuffix(inst *Instance) string {
	if inst.Source != "" {
		return "  " + inst.Source
	}
	return ""
}

// instance writes inst and all instances below it.
func (p *dumper) instance(inst *Instance, depth int) {
	if inst == nil {
		p.line(depth, "<nil instance>")
		return
	}
	p.line(depth, "%s %s%s", inst.ClassName, inst.Name, sourceSuffix(inst))
	for _, c := range inst.Children {
		p.instance(c, depth+1)
	}
}

// file writes f and its requires.
func (p *dumper) file(f *File, depth int) {
	if f == nil {
		p.line(depth, "<nil file>")
		return
	}
	p.line(depth, "%s", f.Path)
	if f.Err != nil {
		p.line(depth+1, "error: %v", f.Err)
		return
	}
	if len(f.Requires) == 0 {
		p.line(depth+1, "<no requires>")
	}
	for _, r := range f.Requires {
		p.require(r, depth+1)
	}
}

// require writes r and the tree of its argument.
func (p *dumper) require(r Require, depth int) {
	var to []string
	if r.Target != nil {
		to = append(to, r.Target.FullName())
	}
	if r.Path != "" {
		to = append(to, r.Path)
	}
	if len(to) == 0 {
		p.line(depth, "Require ✗ unresolved")
	} else {
		p.line(depth, "Require → %s", strings.Join(to, "  "))
	}
	if r.Call == nil || len(r.Call.Args) == 0 {
		return
	}
	// ast.Dump starts at column 0, so indent its lines below this line.
	for _, l := range strings.Split(strings.TrimSuffix(ast.Dump(r.Call.Args[0]), "\n"), "\n") {
		p.line(depth+1, "%s", l)
	}
}
