// Package util holds small types and helpers that more than one package uses.
package util

// Pos is a byte offset into a source file.
type Pos int

// LevelFault tells which stage failed for a file. NoFault means that no stage failed.
type LevelFault int

const (
	NoFault         LevelFault = -1
	LexerLevelFault LevelFault = iota
	ParserLevelFault
	ReadLevelFault
)

// IsWordChar reports whether c is an ASCII letter, a digit or "_".
func IsWordChar(c byte) bool {
	return c == '_' || c >= 'a' && c <= 'z' || c >= 'A' && c <= 'Z' || c >= '0' && c <= '9'
}
