// Package lexer converts Luau source text into a list of tokens.
package lexer

import (
	"errors"
	"fmt"
	"strings"
	"unicode"

	"github.com/jerr3n/rox/util"
	"go.uber.org/zap"
)

// TokenKind tells what a token is.
// Keywords, operators, punctuation and literals all use this one type.
type TokenKind int

const (
	TokenInvalid TokenKind = iota
	TokenEOF

	TokenIdent
	TokenNumber
	TokenString

	// The lexer splits an interpolated string at each {expression}.
	// The tokens of each expression come between the string parts:
	//
	//	`a{x}b{y}c`  ->  INTERP_BEGIN `a{   x   INTERP_MID }b{   y   INTERP_END }c`
	//
	// TokenInterpSimple is a string with no braces.
	// Text keeps the delimiters, so in[Pos:End] is equal to Text.
	TokenInterpSimple
	TokenInterpBegin
	TokenInterpMid
	TokenInterpEnd

	KeywordAnd
	KeywordBreak
	KeywordDo
	KeywordElse
	KeywordElseIf
	KeywordEnd
	KeywordFalse
	KeywordFor
	KeywordFunction
	KeywordIf
	KeywordIn
	KeywordLocal
	KeywordNil
	KeywordNot
	KeywordOr
	KeywordRepeat
	KeywordReturn
	KeywordThen
	KeywordTrue
	KeywordUntil
	KeywordWhile

	OpAdd
	OpSub
	OpMul
	OpDiv
	OpFloor
	OpMod
	OpPow
	OpLen
	OpConcat

	OpEq
	OpNe
	OpLt
	OpLe
	OpGt
	OpGe

	OpAssign
	OpCompoundAdd
	OpCompoundSub
	OpCompoundMul
	OpCompoundDiv
	OpCompoundFloor
	OpCompoundMod
	OpCompoundPow
	OpCompoundConcat

	PunctLParen
	PunctRParen
	PunctLBracket
	PunctRBracket
	PunctLBrace
	PunctRBrace
	PunctComma
	PunctSemicolon
	PunctDot
	PunctColon
	PunctDoubleColon
	PunctEllipsis
	PunctArrow

	// The parser uses these three only in type annotations.
	PunctQuestion
	PunctPipe
	PunctAmp
)

// compounds is a list of operator kinds. No code reads it at this time.
var compounds = []TokenKind{
	OpAdd,
	OpSub,
	OpMul,
	OpDiv,
	OpFloor,
	OpMod,
	OpPow,
	OpLen,
}

// Names gives the source text or the display name of each kind.
// String and the error messages use it.
// Each entry has an index, so the order of the entries is not important.
var Names = [...]string{
	TokenInvalid: "INVALID",
	TokenEOF:     "EOF",
	TokenIdent:   "IDENT",
	TokenNumber:  "NUMBER",
	TokenString:  "STRING",

	TokenInterpSimple: "INTERP_SIMPLE",
	TokenInterpBegin:  "INTERP_BEGIN",
	TokenInterpMid:    "INTERP_MID",
	TokenInterpEnd:    "INTERP_END",

	KeywordAnd:      "and",
	KeywordBreak:    "break",
	KeywordDo:       "do",
	KeywordElse:     "else",
	KeywordElseIf:   "elseif",
	KeywordEnd:      "end",
	KeywordFalse:    "false",
	KeywordFor:      "for",
	KeywordFunction: "function",
	KeywordIf:       "if",
	KeywordIn:       "in",
	KeywordLocal:    "local",
	KeywordNil:      "nil",
	KeywordNot:      "not",
	KeywordOr:       "or",
	KeywordRepeat:   "repeat",
	KeywordReturn:   "return",
	KeywordThen:     "then",
	KeywordTrue:     "true",
	KeywordUntil:    "until",
	KeywordWhile:    "while",

	OpAdd:    "+",
	OpSub:    "-",
	OpMul:    "*",
	OpDiv:    "/",
	OpFloor:  "//",
	OpMod:    "%",
	OpPow:    "^",
	OpLen:    "#",
	OpConcat: "..",

	OpEq: "==",
	OpNe: "~=",
	OpLt: "<",
	OpLe: "<=",
	OpGt: ">",
	OpGe: ">=",

	OpAssign:         "=",
	OpCompoundAdd:    "+=",
	OpCompoundSub:    "-=",
	OpCompoundMul:    "*=",
	OpCompoundDiv:    "/=",
	OpCompoundFloor:  "//=",
	OpCompoundMod:    "%=",
	OpCompoundPow:    "^=",
	OpCompoundConcat: "..=",

	PunctLParen:      "(",
	PunctRParen:      ")",
	PunctLBracket:    "[",
	PunctRBracket:    "]",
	PunctLBrace:      "{",
	PunctRBrace:      "}",
	PunctComma:       ",",
	PunctSemicolon:   ";",
	PunctDot:         ".",
	PunctColon:       ":",
	PunctDoubleColon: "::",
	PunctEllipsis:    "...",
	PunctArrow:       "->",

	PunctQuestion: "?",
	PunctPipe:     "|",
	PunctAmp:      "&",
}

// String returns the text of k.
// For example, fmt.Println(KeywordLocal) prints "local".
func (k TokenKind) String() string {
	if k >= 0 && int(k) < len(Names) && Names[k] != "" {
		return Names[k]
	}
	return fmt.Sprintf("TokenKind(%d)", int(k))
}

// keywords maps each reserved word to its token kind.
var keywords = map[string]TokenKind{
	"and":      KeywordAnd,
	"break":    KeywordBreak,
	"do":       KeywordDo,
	"else":     KeywordElse,
	"elseif":   KeywordElseIf,
	"end":      KeywordEnd,
	"false":    KeywordFalse,
	"for":      KeywordFor,
	"function": KeywordFunction,
	"if":       KeywordIf,
	"in":       KeywordIn,
	"local":    KeywordLocal,
	"nil":      KeywordNil,
	"not":      KeywordNot,
	"or":       KeywordOr,
	"repeat":   KeywordRepeat,
	"return":   KeywordReturn,
	"then":     KeywordThen,
	"true":     KeywordTrue,
	"until":    KeywordUntil,
	"while":    KeywordWhile,
}

// IsKeyword reports whether s is a reserved word.
// A reserved word cannot be a name.
func IsKeyword(s string) bool {
	_, ok := keywords[s]
	return ok
}

// operators maps the text of each operator and punctuation mark to its token kind.
var operators = map[string]TokenKind{
	"+":  OpAdd,
	"-":  OpSub,
	"*":  OpMul,
	"/":  OpDiv,
	"//": OpFloor,
	"%":  OpMod,
	"^":  OpPow,
	"#":  OpLen,
	"..": OpConcat,

	"==": OpEq,
	"~=": OpNe,
	"<":  OpLt,
	"<=": OpLe,
	">":  OpGt,
	">=": OpGe,

	"=":   OpAssign,
	"+=":  OpCompoundAdd,
	"-=":  OpCompoundSub,
	"*=":  OpCompoundMul,
	"/=":  OpCompoundDiv,
	"//=": OpCompoundFloor,
	"%=":  OpCompoundMod,
	"^=":  OpCompoundPow,
	"..=": OpCompoundConcat,

	"(":   PunctLParen,
	")":   PunctRParen,
	"[":   PunctLBracket,
	"]":   PunctRBracket,
	"{":   PunctLBrace,
	"}":   PunctRBrace,
	",":   PunctComma,
	";":   PunctSemicolon,
	".":   PunctDot,
	":":   PunctColon,
	"::":  PunctDoubleColon,
	"...": PunctEllipsis,
	"->":  PunctArrow,

	"?": PunctQuestion,
	"|": PunctPipe,
	"&": PunctAmp,
}

// Pos is a byte offset into the source. It is the same as ast.Pos.
type Pos int

// Token is one token of the source.
// Text is the exact source text, for example "sum", "10", "\"hi\"" or "+=".
// Pos is the offset of the first byte. End is the offset after the last byte.
// NewlineBefore is true when a newline comes between this token and the token before it.
// A newline in a comment also counts.
// The parser uses NewlineBefore to resolve the ambiguity of f followed by (x) on the next line.
type Token struct {
	Kind TokenKind
	// TODO: change Text to *string.
	Text          string
	Pos           util.Pos
	End           util.Pos
	NewlineBefore bool
}

// Lexer splits in into tokens. The last token is always EOF.
// Lexer continues after an error. It logs each error and returns the last one.
// logger can be nil.
func Lexer(in string, logger *zap.Logger) (*[]Token, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	logger.Debug("lex start", zap.Int("bytes", len(in)))
	pos := 0
	tokens := []Token{}
	var err error = nil

	// fail keeps e as the error to return, and logs e with its start offset.
	fail := func(at int, e error) {
		err = e
		logger.Error("lex error", zap.Int("pos", at), zap.Error(e))
	}

	// peek returns the byte n positions after pos.
	// It returns '\x03' after the end of the input.
	peek := func(n int) rune {
		if pos+n >= len(in) {
			return '\x03'
		}
		return rune(in[pos+n])
	}

	isDigit := func(c rune) bool {
		if c >= '0' && c <= '9' {
			return true
		}
		return false
	}

	// longLevel returns the level of the long bracket at pos.
	// The level is 0 for [[, 1 for [=[, 2 for [==[, and so on.
	// longLevel returns -1 when pos is not at a long bracket.
	longLevel := func() int {
		if peek(0) != '[' {
			return -1
		}
		lvl := 0
		for peek(1+lvl) == '=' {
			lvl++
		}
		if peek(1+lvl) != '[' {
			return -1
		}
		return lvl
	}

	// skipLong moves pos after a long bracket such as [==[ ... ]==].
	// Only a closing bracket of the same level ends it.
	// skipLong returns false if the input ends first.
	skipLong := func(lvl int) bool {
		pos += lvl + 2
		for pos < len(in) {
			if peek(0) == ']' {
				count := 0
				for peek(1+count) == '=' {
					count++
				}
				if count == lvl && peek(1+count) == ']' {
					pos += lvl + 2
					return true
				}
			}
			pos++
		}
		return false
	}

	// braces has one entry for each { that is still open.
	// The entry is true when the { opens an interpolation, as in `a{.
	// The entry is false for a table or a block.
	// A } that closes an interpolation continues the string. It is not a PunctRBrace.
	var braces []bool

	// interpPart reads the text of an interpolated string after its opening ` or }.
	// It reads up to and includes the ` or { that ends the text.
	// It returns true when { ends the text, because an expression comes next.
	interpPart := func(start int) bool {
		// A backslash escapes the next character, so \` and \{ stay in the text.
		for pos < len(in) && peek(0) != '`' && peek(0) != '{' && peek(0) != '\n' {
			if peek(0) == '\\' && pos+1 < len(in) {
				switch {
				// \u{41} is an escape. It is not an expression.
				case peek(1) == 'u' && peek(2) == '{':
					for pos < len(in) && peek(0) != '}' && peek(0) != '`' && peek(0) != '\n' {
						pos++
					}
				// \z skips all whitespace after it, and newlines too.
				case peek(1) == 'z':
					pos += 2
					for pos < len(in) && strings.IndexByte(" \t\n\r\v\f", in[pos]) >= 0 {
						pos++
					}
					continue
				default:
					pos++
				}
			}
			pos++
		}
		switch peek(0) {
		case '{':
			pos++
			if peek(0) == '{' {
				fail(pos, errors.New("double braces aren't allowed in an interpolated string; use \\{ for a literal {"))
			}
			braces = append(braces, true)
			return true
		case '`':
			pos++
		default:
			fail(start, errors.New("unterminated interpolated string"))
		}
		return false
	}

	for pos < len(in) {
		skipStart := pos
		// This loop skips whitespace and comments.
	WhiteSpaceChecker:
		for {
			switch {
			case peek(0) == ' ', peek(0) == '\n', peek(0) == '\t', peek(0) == '\r':
				pos++

			case peek(0) == '-' && peek(1) == '-':
				commentStart := pos
				pos += 2
				// A long comment --[[ ... ]] can continue across lines.
				// Any other comment ends at the end of the line.
				// This includes --[ and --[= when they do not make a full long bracket.
				if lvl := longLevel(); lvl >= 0 {
					if !skipLong(lvl) {
						fail(commentStart, errors.New("unterminated long comment"))
					}
				} else {
					for pos < len(in) && peek(0) != '\n' {
						pos++
					}
				}

			default:
				break WhiteSpaceChecker
			}
		}
		// Whitespace at the end of the input can leave nothing to read.
		if pos >= len(in) {
			break
		}
		start := pos
		cur := peek(0)

		switch {
		case unicode.IsLetter(cur), cur == '_':
			for {
				if unicode.IsLetter(peek(0)) || isDigit(peek(0)) || peek(0) == '_' {
					pos++
				} else {
					break
				}
			}
			word := in[start:pos]
			enum, ok := keywords[word]
			if ok {
				tokens = append(tokens, Token{
					Kind: enum,
					Text: word,
				})
			} else {
				tokens = append(tokens, Token{
					Kind: TokenIdent,
					Text: word,
				})
			}
		case isDigit(cur), cur == '.' && isDigit(peek(1)):
			cont := func() {
				for {
					if isDigit(peek(0)) || peek(0) == '_' {
						pos++
					} else {
						break
					}
				}
			}
			// A number is hexadecimal (0x), binary (0b) or decimal.
			if peek(0) == '0' && (peek(1) == 'x' || peek(1) == 'X') {
				pos++
				pos++
				for {
					c := peek(0)
					if (isDigit(c) || (c >= 'a' && c <= 'f') || (c >= 'A' && c <= 'F')) || c == '_' {
						pos++
					} else {
						break
					}
				}
			} else if peek(0) == '0' && (peek(1) == 'b' || peek(1) == 'B') {
				pos++
				pos++
				for {
					c := peek(0)
					if c == '0' || c == '1' || c == '_' {
						pos++
					} else {
						break
					}
				}
			} else {
				// A decimal number has a whole part, an optional fraction and an optional exponent.
				// Examples are 10, 3.14, .5 and 2.5e-3.
				// The whole part or the fraction can be missing, as in .5 or 1e6.
				cont()
				// A second dot is the concat operator, as in 1..2. Do not read it as part of the number.
				if peek(0) == '.' && peek(1) != '.' {
					pos++
					cont()
				}
				if peek(0) == 'e' || peek(0) == 'E' {
					pos++
					if peek(0) == '+' || peek(0) == '-' {
						pos++
					}
					cont()
				}
			}
			tokens = append(tokens, Token{
				Kind: TokenNumber,
				Text: in[start:pos],
			})

		case cur == '"', cur == '\'':
			pos++
			// A raw newline ends the string too early. This is an error.
			// A backslash escapes the next character.
			// Thus \" and \' do not end the string, and \<newline> continues the string on the next line.
			for pos < len(in) && peek(0) != cur && peek(0) != '\n' {
				if peek(0) == '\\' && pos+1 < len(in) {
					pos++
				}
				pos++
			}
			if peek(0) == cur {
				pos++
			} else {
				fail(start, errors.New("unterminated string"))
			}
			tokens = append(tokens, Token{
				Kind: TokenString,
				Text: in[start:pos],
			})

		case cur == '`':
			pos++
			kind := TokenInterpSimple
			if interpPart(start) {
				kind = TokenInterpBegin
			}
			tokens = append(tokens, Token{Kind: kind, Text: in[start:pos]})

		// This } ends an {expression}, and the string continues.
		case cur == '}' && len(braces) > 0 && braces[len(braces)-1]:
			braces = braces[:len(braces)-1]
			pos++
			kind := TokenInterpEnd
			if interpPart(start) {
				kind = TokenInterpMid
			}
			tokens = append(tokens, Token{Kind: kind, Text: in[start:pos]})

		// A long string such as [[text]] or [==[text]==] has no escapes.
		case cur == '[' && longLevel() >= 0:
			if !skipLong(longLevel()) {
				fail(start, errors.New("unterminated long string"))
			}
			tokens = append(tokens, Token{
				Kind: TokenString,
				Text: in[start:pos],
			})

		default:
			next := peek(1)
			// Try the longest operator first: three characters, then two, then one.
			triple := string([]rune{cur, next, peek(2)})
			op, exists := operators[triple]
			if exists {
				tokens = append(tokens, Token{
					Kind: op,
					Text: triple,
				})
				pos += 3
				break
			}
			double := string([]rune{cur, next})
			op, exists = operators[double]
			if exists {
				tokens = append(tokens, Token{
					Kind: op,
					Text: double,
				})
				pos += 2
				break
			}
			op, exists = operators[string(cur)]
			if exists {
				switch op {
				case PunctLBrace:
					braces = append(braces, false)
				case PunctRBrace:
					if len(braces) > 0 {
						braces = braces[:len(braces)-1]
					}
				}
				tokens = append(tokens, Token{
					Kind: op,
					Text: string(cur),
				})
				pos++
				break
			}
			// Luau does not know this character.
			// Keep it as an INVALID token and move past it. If not, the loop reads the same byte again and again.
			fail(pos, fmt.Errorf("unknown character %q", in[pos]))
			tokens = append(tokens, Token{
				Kind: TokenInvalid,
				Text: in[pos : pos+1],
			})
			pos++
		}

		// Each case above appends one token. Set its position here, not in each case.
		tk := &tokens[len(tokens)-1]
		tk.Pos = util.Pos(start)
		tk.End = util.Pos(pos)
		tk.NewlineBefore = strings.IndexByte(in[skipStart:start], '\n') >= 0
	}
	tokens = append(tokens, Token{
		Kind: TokenEOF,
		Pos:  util.Pos(len(in)),
		End:  util.Pos(len(in)),
	})
	logger.Debug("lex done", zap.Int("tokens", len(tokens)), zap.Bool("ok", err == nil))
	return &tokens, err
}
