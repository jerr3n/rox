// Package bundling joins a Luau script and the modules that it requires into one source file.
// It also builds a full Verde project, with one bundle for each script.
package bundling

import (
	"fmt"
	"maps"
	"os"
	"path/filepath"
	"slices"
	"strings"
	"unicode/utf8"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/lexer"
	"github.com/jerr3n/rox/parser"
	"github.com/jerr3n/rox/printer"
	"github.com/jerr3n/rox/scope"
	"github.com/jerr3n/rox/util"
	"github.com/jerr3n/rox/xfile"
	"go.uber.org/zap"
)

// LoadError is the error when Load cannot read, lex or parse some files.
// Load already logged each file with its own error.
type LoadError struct {
	Broken []string
}

func (e *LoadError) Error() string {
	return fmt.Sprintf("failed to load %s", strings.Join(e.Broken, ", "))
}

// CycleError is the error when files require each other in a loop.
// The first path and the last path in Cycle are the same.
type CycleError struct {
	Cycle []string
}

func (e *CycleError) Error() string {
	return fmt.Sprintf("cyclic require: %s", strings.Join(e.Cycle, " -> "))
}

// Bundle reads entry and each file that it requires, and returns them as one Luau source.
// Each pass runs on the bundled tree, in order, before the printer writes it.
// logger can be nil.
func Bundle(proj *xfile.Project, entry string, logger *zap.Logger, passes ...func(*ast.Block) *ast.Block) (string, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	files, err := Load(proj, entry, logger)
	if err != nil {
		return "", err
	}
	ordered, err := Order(files)
	if err != nil {
		return "", err
	}
	for _, f := range ordered {
		logger.Debug("output", zap.String("path", f.Path))
	}
	block := Emit(ordered, Names(ordered), Resolve(ordered))
	bindScripts(ordered, logger)
	for _, pass := range passes {
		block = pass(block)
	}
	return printer.Printer(block, printer.Config{Indent: "\t"}, logger), nil
}

// Compile runs passes on the file at path alone, and returns the printed result.
// Compile does not follow requires as Bundle does. The requires stay as they are.
// logger can be nil.
func Compile(path string, logger *zap.Logger, passes ...func(*ast.Block) *ast.Block) (string, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	src, err := os.ReadFile(path)
	if err != nil {
		return "", err
	}
	fileLogger := logger.With(zap.String("path", path))
	lexed, err := lexer.Lexer(string(src), fileLogger)
	if err != nil {
		return "", err
	}
	block, err := parser.Parser(*lexed, fileLogger)
	if err != nil {
		return "", err
	}
	for _, pass := range passes {
		block = pass(block)
	}
	return printer.Printer(block, printer.Config{Indent: "\t"}, logger), nil
}

// Load reads, lexes and parses entry and each file that it requires, directly or indirectly.
// The order is breadth first, and entry is the first file in the result.
// Load logs each file that fails, and returns a *LoadError with the names of all these files.
// logger can be nil.
func Load(proj *xfile.Project, entry string, logger *zap.Logger) ([]*xfile.File, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	entry = canon(entry)
	seen := map[string]bool{entry: true}
	queue := []string{entry}
	var files []*xfile.File
	for len(queue) > 0 {
		f := &xfile.File{Path: queue[0], Instance: proj.File(queue[0])}
		queue = queue[1:]
		files = append(files, f)
		src, err := os.ReadFile(f.Path)
		if err != nil {
			f.Fault, f.Err = util.ReadLevelFault, err
			logger.Error("read fail", zap.String("path", f.Path), zap.Error(err))
			continue
		}
		logger.Debug("read ok", zap.String("path", f.Path))
		fileLogger := logger.With(zap.String("path", f.Path))
		lexed, err := lexer.Lexer(string(src), fileLogger)
		if err != nil {
			f.Fault, f.Err = util.LexerLevelFault, err
			logger.Error("lex fail", zap.String("path", f.Path), zap.Error(err))
			continue
		}
		logger.Debug("lex ok", zap.String("path", f.Path))
		block, err := parser.Parser(*lexed, fileLogger)
		if err != nil {
			f.Fault, f.Err = util.ParserLevelFault, err
			logger.Error("parse fail", zap.String("path", f.Path), zap.Error(err))
			continue
		}
		logger.Debug("parse ok", zap.String("path", f.Path))
		f.Fault = util.NoFault
		f.Block = block
		f.Requires = proj.Requires(f.Block, f.Path)
		for i, r := range f.Requires {
			if r.Path == "" {
				continue
			}
			r.Path = canon(r.Path)
			f.Requires[i].Path = r.Path
			if !seen[r.Path] {
				seen[r.Path] = true
				queue = append(queue, r.Path)
			}
		}
	}
	// Load already logged each broken file. Collect all of them and then stop one time.
	var broken []string
	for _, file := range files {
		if file.Fault > util.NoFault {
			broken = append(broken, file.Path)
			continue
		}
		logger.Debug("file ok", zap.String("file", file.Path))
		for _, require := range file.Requires {
			switch {
			case require.Path != "":
				logger.Debug("require ok",
					zap.String("path", file.Path),
					zap.String("require", require.Path),
				)
			case require.IsString():
				// A path that names no file is a typing error or a missing file.
				return nil, fmt.Errorf("%s: require at byte %d couldn't be resolved", file.Path, require.Call.Start)
			default:
				// The require is an asset id, a value that is known only at run time,
				// or an instance with no Luau source. Roblox loads it when the bundle runs.
				target := "<unknown instance>"
				if require.Target != nil {
					target = require.Target.FullName()
				}
				logger.Warn("require left for run time",
					zap.String("path", file.Path),
					zap.Int("byte", int(require.Call.Start)),
					zap.String("target", target),
				)
			}
		}
	}
	if len(broken) > 0 {
		return nil, &LoadError{Broken: broken}
	}
	return files, nil
}

// canon returns the one form of a path that Load uses.
// Thus Load reads a file only one time, when a string require and an instance require both get to it.
// The path is relative to the working directory when possible. If not, it is absolute.
func canon(p string) string {
	abs, err := filepath.Abs(p)
	if err != nil {
		return filepath.Clean(p)
	}
	wd, err := os.Getwd()
	if err != nil {
		return abs
	}
	if rel, err := filepath.Rel(wd, abs); err == nil {
		return rel
	}
	return abs
}

// visitStatus tells how far Order got with a file.
type visitStatus int

const (
	unvisited visitStatus = iota
	visiting
	visited
)

type orderer struct {
	lookup map[string]*xfile.File
	state  map[string]visitStatus
	// stack holds the files that Order is visiting, with the outermost first.
	stack  []string
	output []*xfile.File
}

// Order sorts files so that each file comes after the files that it requires.
// files[0] is the entry, and it comes last.
// A loop of requires gives a *CycleError.
func Order(files []*xfile.File) ([]*xfile.File, error) {
	o := &orderer{
		lookup: map[string]*xfile.File{},
		state:  map[string]visitStatus{},
	}
	for _, file := range files {
		o.lookup[file.Path] = file
		o.state[file.Path] = unvisited
	}
	if err := o.visit(files[0].Path); err != nil {
		return nil, err
	}
	return o.output, nil
}

func (o *orderer) visit(path string) error {
	switch o.state[path] {
	case visiting:
		i := slices.Index(o.stack, path)
		return &CycleError{Cycle: append(slices.Clone(o.stack[i:]), path)}
	case visited:
		return nil
	case unvisited:
	}
	o.state[path] = visiting
	o.stack = append(o.stack, path)
	file := o.lookup[path]
	for _, r := range file.Requires {
		if r.Path == "" {
			// Roblox loads this require at run time.
			continue
		}
		if err := o.visit(r.Path); err != nil {
			return err
		}
	}
	o.output = append(o.output, file)
	o.stack = o.stack[:len(o.stack)-1]
	o.state[path] = visited
	return nil
}

// Names gives each file the name of the local that holds its module.
// The name comes from the path, so a/b.luau becomes __mod_a_b.
func Names(files []*xfile.File) map[string]string {
	names := map[string]string{}
	for _, t := range files {
		path := t.Path
		ext := filepath.Ext(path)
		res := strings.TrimSuffix(path, ext)
		var sanitized strings.Builder
		for _, c := range res {
			if c <= utf8.RuneSelf && util.IsWordChar(byte(c)) {
				sanitized.WriteString(string(c))
			} else {
				// Each character that is not an ASCII word character becomes "_".
				// Thus paths with many non-Latin characters can give the same name.
				sanitized.WriteString("_")
			}
		}
		prefixed := fmt.Sprintf("__mod_%s", sanitized.String())
		vals := slices.Collect(maps.Values(names))
		if slices.Contains(vals, prefixed) {
			count := 1
			for _, v := range vals {
				// This prefix match also counts names that only start with prefixed.
				// The count is then too high, but the name is still different from the others.
				if strings.HasPrefix(v, prefixed) {
					count++
				}
			}
			names[path] = fmt.Sprintf("%s_instance%d", prefixed, count)
		} else {
			names[path] = prefixed
		}
	}
	return names
}

// Resolve links each variable in each file to its symbol. The map key is the file path.
// An Info is correct only for the tree that it came from.
// After Emit changes that tree, the Info is no longer correct.
func Resolve(files []*xfile.File) map[string]*scope.Info {
	infos := map[string]*scope.Info{}
	for _, f := range files {
		infos[f.Path] = scope.Resolve(f.Block)
	}
	return infos
}

// Emit joins ordered files, as Order returns them, into one block.
// Each require becomes the name of the module that it loads.
// Each module except the entry goes into a function that runs one time.
// The entry goes at the bottom with no change.
// infos must come from Resolve on the same files, before any change.
func Emit(ordered []*xfile.File, names map[string]string, infos map[string]*scope.Info) *ast.Block {
	entry := ordered[len(ordered)-1]
	var bundle []ast.Stmt
	for _, t := range ordered {
		m := map[*ast.Call]string{}
		for _, r := range t.Requires {
			if r.Path != "" {
				m[r.Call] = names[r.Path]
			}
		}
		ast.RewriteBlock(t.Block, func(expr ast.Expr) ast.Expr {
			call, ok := expr.(*ast.Call)
			if !ok {
				return expr
			}
			name, inMap := m[call]
			if inMap {
				return &ast.Ident{
					Name: name,
				}
			}
			return expr
		}, func(stmt ast.Stmt) []ast.Stmt {
			callstmt, ok := stmt.(*ast.CallStmt)
			if !ok {
				return []ast.Stmt{stmt}
			}
			_, ok2 := callstmt.Call.(*ast.Ident)
			// A require used as a statement is now a bare name, which is not a valid statement.
			// The module already ran in its wrapper, so delete the statement.
			if ok2 {
				return nil
			}
			return []ast.Stmt{stmt}
		})
		if t == entry {
			bundle = append(bundle, t.Block.Stmts...)
			continue
		}
		// local __mod_x = (function() <t.Block> end)()
		wrapped := &ast.Local{
			Names: []*ast.Binding{{Name: &ast.Ident{Name: names[t.Path]}}},
			Values: []ast.Expr{&ast.Call{
				Fn: &ast.Paren{X: &ast.Func{Body: &ast.FuncBody{Body: t.Block}}},
			}},
		}
		bundle = append(bundle, wrapped)
	}
	return &ast.Block{Stmts: bundle}
}
