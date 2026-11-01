package strip

import (
	"os"
	"os/exec"
	"path/filepath"
	"regexp"
	"strings"
	"testing"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/bundling"
	"github.com/jerr3n/rox/hoisting"
	"github.com/jerr3n/rox/inlining"
	"github.com/jerr3n/rox/lexer"
	"github.com/jerr3n/rox/parser"
	"github.com/jerr3n/rox/printer"
	"github.com/jerr3n/rox/scope"
	"github.com/jerr3n/rox/simplify"
	"github.com/jerr3n/rox/xfile"
)

func parse(t *testing.T, code string) *ast.Block {
	t.Helper()
	lex, err := lexer.Lexer(code, nil)
	if err != nil {
		t.Fatal(err)
	}
	block, err := parser.Parser(*lex, nil)
	if err != nil {
		t.Fatal(err)
	}
	return block
}

func render(b *ast.Block) string {
	return printer.Printer(b, printer.Config{Indent: "\t"}, nil)
}

func TestNth(t *testing.T) {
	seen := map[string]bool{}
	for i := range 20000 {
		name := nth(i)
		if seen[name] {
			t.Fatalf("nth(%d) = %q repeats", i, name)
		}
		seen[name] = true
		if name[0] >= '0' && name[0] <= '9' {
			t.Fatalf("nth(%d) = %q starts with a digit", i, name)
		}
	}
	if nth(0) != "a" || nth(len(firstChars)) != "aa" {
		t.Errorf("unexpected start: %q, %q", nth(0), nth(len(firstChars)))
	}
}

// Every local is renamed to something new, and globals, fields, keys and
// self keep their names.
func TestLocals(t *testing.T) {
	src, err := os.ReadFile("test/names.luau")
	if err != nil {
		t.Fatal(err)
	}
	before := parse(t, string(src))
	oldLocals := map[string]bool{}
	for _, sym := range scope.Resolve(before).Symbols {
		if sym.Kind != scope.Global && sym.Kind != scope.Self {
			oldLocals[sym.Name] = true
		}
	}

	out := render(Locals(before))
	after := parse(t, out)
	info := scope.Resolve(after)

	for _, g := range []string{"print", "setmetatable", "select", "shout"} {
		if info.Globals[g] == nil {
			t.Errorf("global %s lost\n%s", g, out)
		}
	}
	if len(info.Globals) != 4 {
		t.Errorf("globals changed: %v\n%s", info.Globals, out)
	}
	names := map[string]*scope.Symbol{}
	for _, sym := range info.Symbols {
		if sym.Kind == scope.Global || sym.Kind == scope.Self {
			continue
		}
		if prev, ok := names[sym.Name]; ok && prev != sym {
			t.Errorf("two locals named %s", sym.Name)
		}
		names[sym.Name] = sym
		if lexer.IsKeyword(sym.Name) {
			t.Errorf("local named keyword %s", sym.Name)
		}
		if len(sym.Name) > 2 {
			t.Errorf("local %s is longer than it needs to be", sym.Name)
		}
	}
	for old := range oldLocals {
		if len(old) > 2 && names[old] != nil {
			t.Errorf("source name %s survived\n%s", old, out)
		}
	}
	for _, field := range []string{"count", "alpha", "gamma", "__index", "bump", "new", "inner", "deep", "withSelf", "fast"} {
		found := false
		ast.Inspect(after, func(n ast.Node) bool {
			if id, ok := n.(*ast.Ident); ok && id.Name == field {
				found = true
			}
			return !found
		})
		if !found {
			t.Errorf("field/method %s renamed\n%s", field, out)
		}
	}
}

func run(t *testing.T, luau, file string) string {
	t.Helper()
	out, err := exec.Command(luau, file).CombinedOutput()
	if err != nil {
		t.Fatalf("%s: %v\n%s", file, err, out)
	}
	return string(out)
}

func TestLocalsKeepBehaviour(t *testing.T) {
	luau, err := exec.LookPath("luau")
	if err != nil {
		t.Skip("luau not on PATH")
	}
	var files []string
	for _, pattern := range []string{"test/*.luau", "../inlining/test/*.luau", "../simplify/test/*.luau"} {
		m, _ := filepath.Glob(pattern)
		files = append(files, m...)
	}
	for _, file := range files {
		t.Run(filepath.Base(file), func(t *testing.T) {
			src, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			out := filepath.Join(t.TempDir(), "stripped.luau")
			if err := os.WriteFile(out, []byte(render(Locals(parse(t, string(src))))), 0o644); err != nil {
				t.Fatal(err)
			}
			if want, got := run(t, luau, file), run(t, luau, out); got != want {
				t.Errorf("output changed\nwant:\n%s\ngot:\n%s", want, got)
			}
		})
	}
}

// The whole pipeline, with and without stripping, on the bundling example.
func TestBundleKeepsBehaviour(t *testing.T) {
	luau, err := exec.LookPath("luau")
	if err != nil {
		t.Skip("luau not on PATH")
	}
	entry := "../bundling/test/example/before/main.luau"
	passes := []func(*ast.Block) *ast.Block{
		hoisting.Unwrap, hoisting.InlineAliases, hoisting.SplitTables, inlining.Inline, simplify.RemoveDead,
	}
	dir := t.TempDir()
	var outputs []string
	for i, extra := range [][]func(*ast.Block) *ast.Block{nil, {Locals}} {
		src, err := bundling.Bundle(&xfile.Sourcemap{}, entry, nil, append(passes[:len(passes):len(passes)], extra...)...)
		if err != nil {
			t.Fatal(err)
		}
		out := filepath.Join(dir, []string{"plain.luau", "stripped.luau"}[i])
		if err := os.WriteFile(out, []byte(src), 0o644); err != nil {
			t.Fatal(err)
		}
		outputs = append(outputs, run(t, luau, out))
	}
	if outputs[0] != outputs[1] {
		t.Errorf("output changed\nwant:\n%s\ngot:\n%s", outputs[0], outputs[1])
	}
}

var debugName = regexp.MustCompile(`(?m)^Function \d+ \(([^)]*)\):`)

// No function in the bytecode is named after anything in the source: each
// is nameless (??) or named after a stripped local.
func TestNoFunctionNames(t *testing.T) {
	compile, err := exec.LookPath("luau-compile")
	if err != nil {
		t.Skip("luau-compile not on PATH")
	}
	src, err := os.ReadFile("test/names.luau")
	if err != nil {
		t.Fatal(err)
	}
	stripped := render(Locals(parse(t, string(src))))
	out := filepath.Join(t.TempDir(), "stripped.luau")
	if err := os.WriteFile(out, []byte(stripped), 0o644); err != nil {
		t.Fatal(err)
	}
	dump, err := exec.Command(compile, "--text", "-g1", out).CombinedOutput()
	if err != nil {
		t.Fatalf("%v\n%s", err, dump)
	}
	matches := debugName.FindAllStringSubmatch(string(dump), -1)
	if len(matches) == 0 {
		t.Fatalf("no functions in dump\n%s", dump)
	}
	for _, m := range matches {
		if name := m[1]; name != "??" && len(name) > 2 {
			t.Errorf("function named %q in bytecode\n%s", name, stripped)
		}
	}
	for _, line := range strings.Split(stripped, "\n") {
		if strings.HasPrefix(strings.TrimSpace(line), "function ") {
			t.Errorf("declaration left in: %s", line)
		}
	}
}
