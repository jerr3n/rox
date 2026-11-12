package xfile

import (
	"os"
	"path/filepath"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/lexer"
	"github.com/jerr3n/rox/parser"
	"github.com/jerr3n/rox/util"
)

// File is one source file and the requires in it.
// Instance is the instance that the project makes from Path, or nil.
// Block is nil when Err is set.
// Err is the error when the read, lex or parse failed.
type File struct {
	Path     string
	Instance *Instance
	Block    *ast.Block
	Requires []Require
	Err      error
	Fault    util.LevelFault
}

// Follow reads, lexes and parses entry and each file that it requires, directly or indirectly.
// The order is breadth first. A file that fails stays in the result, with Fault and Err set.
//
// Deprecated: use bundling.Load, which also logs and collects errors.
// Follow stays only for TestFollow.
func (proj *Project) Follow(entry string) []*File {
	entry = filepath.Clean(entry)
	seen := map[string]bool{entry: true}
	queue := []string{entry}
	var out []*File
	for len(queue) > 0 {
		f := &File{Path: queue[0]}
		queue = queue[1:]
		out = append(out, f)

		var lexed *[]lexer.Token
		var err error
		var block *ast.Block
		src, err := os.ReadFile(f.Path)
		if err == nil {
			lexed, err = lexer.Lexer(string(src), nil)
			if err == nil {
				block, err = parser.Parser(*lexed, nil)
				if err != nil {
					f.Fault = util.ParserLevelFault
				} else {
					f.Fault = util.NoFault
					f.Block = block
				}
			} else {
				f.Fault = util.LexerLevelFault
			}
		} else {
			f.Fault = util.ReadLevelFault
		}
		f.Err = err
		if f.Err != nil {
			continue
		}
		f.Requires = proj.Requires(f.Block, f.Path)
		for _, r := range f.Requires {
			if r.Path != "" && !seen[r.Path] {
				seen[r.Path] = true
				queue = append(queue, r.Path)
			}
		}
	}
	return out
}
