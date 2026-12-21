package xfile

import (
	"encoding/json"
	"os"
	"path/filepath"
	"strings"
)

// A require such as require("@pkg/x") finds "pkg" in the "aliases" table of the nearest .luaurc that has it.
// The search starts in the directory of the file and goes up.
// Alias names ignore case. The path of an alias is relative to the directory of its .luaurc:
//
//	{ "aliases": { "pkg": "./Packages" } }
//
// A .luaurc file is JSON, but Luau also accepts comments and trailing commas in it.
//
// resolveAlias returns the path for alias, as seen from a file in dir.
// It returns "" when no .luaurc above dir defines alias.
func resolveAlias(alias, dir string) string {
	alias = strings.ToLower(alias)
	for {
		if aliases, ok := readLuaurc(filepath.Join(dir, ".luaurc")); ok {
			for name, target := range aliases {
				if strings.ToLower(name) == alias {
					return joinPath(dir, target)
				}
			}
		}
		parent := filepath.Dir(dir)
		if parent == dir {
			return ""
		}
		dir = parent
	}
}

// readLuaurc returns the aliases in the .luaurc at path.
// ok is false when it cannot read or parse the file.
func readLuaurc(path string) (aliases map[string]string, ok bool) {
	src, err := os.ReadFile(path)
	if err != nil {
		return nil, false
	}
	var config struct {
		Aliases map[string]string `json:"aliases"`
	}
	if err := json.Unmarshal(strictJSON(src), &config); err != nil {
		return nil, false
	}
	return config.Aliases, true
}

// strictJSON removes the // and /* */ comments and the trailing commas that .luaurc accepts.
// encoding/json can then read the result.
func strictJSON(src []byte) []byte {
	return dropTrailingCommas(dropComments(src))
}

// skipString returns the index of the quote that closes the string that starts at src[i].
func skipString(src []byte, i int) int {
	for j := i + 1; j < len(src); j++ {
		switch src[j] {
		case '\\':
			j++
		case '"':
			return j
		}
	}
	return len(src) - 1
}

// dropComments removes the // and /* */ comments outside strings.
func dropComments(src []byte) []byte {
	out := make([]byte, 0, len(src))
	for i := 0; i < len(src); i++ {
		switch {
		case src[i] == '"':
			j := skipString(src, i)
			out = append(out, src[i:j+1]...)
			i = j
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '/':
			for i+1 < len(src) && src[i+1] != '\n' {
				i++
			}
		case src[i] == '/' && i+1 < len(src) && src[i+1] == '*':
			end := strings.Index(string(src[i+2:]), "*/")
			if end < 0 {
				return out
			}
			i += 2 + end + 1
		default:
			out = append(out, src[i])
		}
	}
	return out
}

// dropTrailingCommas removes each comma outside strings that has only whitespace between it and } or ].
func dropTrailingCommas(src []byte) []byte {
	out := make([]byte, 0, len(src))
	for i := 0; i < len(src); i++ {
		switch src[i] {
		case '"':
			j := skipString(src, i)
			out = append(out, src[i:j+1]...)
			i = j
		case ',':
			j := i + 1
			for j < len(src) && strings.ContainsRune(" \t\r\n", rune(src[j])) {
				j++
			}
			if j < len(src) && (src[j] == '}' || src[j] == ']') {
				continue
			}
			out = append(out, ',')
		default:
			out = append(out, src[i])
		}
	}
	return out
}
