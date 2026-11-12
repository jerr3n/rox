// Package parser builds an ast.Block from the tokens of the lexer.
package parser

import (
	"errors"
	"fmt"
	"strconv"
	"strings"
	"unicode"
	"unicode/utf8"

	"github.com/jerr3n/rox/ast"
	"github.com/jerr3n/rox/lexer"
	"github.com/jerr3n/rox/util"
	"go.uber.org/zap"
)

// binaryOp gives the binding strength of a binary operator.
// An operator joins an expression only if its left priority is more than the current limit.
// The parser then reads the right side with right as the new limit.
// When right is less than left, the operator is right-associative, so 2^3^2 is 2^(3^2).
type binaryOp struct {
	left, right int
	op          ast.BinaryOp
}

// binaryOps uses the Luau priorities. The lowest number binds the most loosely.
var binaryOps = map[lexer.TokenKind]binaryOp{
	lexer.KeywordOr:  {1, 1, ast.OpOr},
	lexer.KeywordAnd: {2, 2, ast.OpAnd},

	lexer.OpEq: {3, 3, ast.OpEq},
	lexer.OpNe: {3, 3, ast.OpNe},
	lexer.OpLt: {3, 3, ast.OpLt},
	lexer.OpLe: {3, 3, ast.OpLe},
	lexer.OpGt: {3, 3, ast.OpGt},
	lexer.OpGe: {3, 3, ast.OpGe},

	// Concat is right-associative.
	lexer.OpConcat: {5, 4, ast.OpConcat},

	lexer.OpAdd: {6, 6, ast.OpAdd},
	lexer.OpSub: {6, 6, ast.OpSub},

	lexer.OpMul:   {7, 7, ast.OpMul},
	lexer.OpDiv:   {7, 7, ast.OpDiv},
	lexer.OpFloor: {7, 7, ast.OpFloorDiv},
	lexer.OpMod:   {7, 7, ast.OpMod},

	// Power is right-associative.
	lexer.OpPow: {10, 9, ast.OpPow},
}

// unaryOps are the prefix operators.
// Each one parses its operand with unaryPriority as the limit.
// Thus -x^2 is -(x^2), but -x+1 is (-x)+1.
var unaryOps = map[lexer.TokenKind]ast.UnaryOp{
	lexer.OpSub:      ast.OpNeg,
	lexer.KeywordNot: ast.OpNot,
	lexer.OpLen:      ast.OpLen,
}

// compoundOps maps each compound assignment token to its binary operator.
var compoundOps = map[lexer.TokenKind]ast.BinaryOp{
	lexer.OpCompoundAdd:    ast.OpAdd,
	lexer.OpCompoundSub:    ast.OpSub,
	lexer.OpCompoundMul:    ast.OpMul,
	lexer.OpCompoundDiv:    ast.OpDiv,
	lexer.OpCompoundFloor:  ast.OpFloorDiv,
	lexer.OpCompoundMod:    ast.OpMod,
	lexer.OpCompoundPow:    ast.OpPow,
	lexer.OpCompoundConcat: ast.OpConcat,
}

// unaryPriority is more than all binary priorities except power.
const unaryPriority = 8

// isAssignable reports whether target can be on the left side of "=".
func isAssignable(target ast.Expr) bool {
	switch target.(type) {
	case *ast.Ident, *ast.Field, *ast.Index:
		return true
	default:
		return false
	}
}

// Parser builds a block from tokens that lexer.Lexer returns.
// It stops at the first error and logs the error with the token where it stopped.
// logger can be nil.
func Parser(in []lexer.Token, logger *zap.Logger) (*ast.Block, error) {
	if logger == nil {
		logger = zap.NewNop()
	}
	logger.Debug("parse start", zap.Int("tokens", len(in)))
	pos := 0
	// prev is the end offset of the last token that advance read.
	// The parser uses it as the Stop of the node that it completes.
	prev := 0
	// The parse functions call each other, so they are declared first and set below.
	var parseLocal func() (ast.Stmt, error)
	var parseIf func() (ast.Stmt, error)
	var parseWhile func() (ast.Stmt, error)
	var parseDo func() (ast.Stmt, error)
	var parseFor func() (ast.Stmt, error)
	var parseRepeat func() (ast.Stmt, error)
	var parseFunctionDecl func() (ast.Stmt, error)
	var parseExprStatement func() (ast.Stmt, error)
	var parseStatement func() (ast.Stmt, error)
	var parseBlock func() (*ast.Block, error)
	var parseReturn func() (ast.Stmt, error)
	var parseExprList func() ([]ast.Expr, error)
	var parseBinding func() (*ast.Binding, error)
	var parseFuncBody func() (*ast.FuncBody, error)
	var peek func() lexer.Token
	var peekAt func(n int) lexer.Token
	var advance func() lexer.Token
	var accept func(kind lexer.TokenKind) bool
	var expect func(kind lexer.TokenKind) (*lexer.Token, error)
	var spanOf func(tok lexer.Token) ast.Span
	var dcodeStr func(str string) (string, error)
	var parseName func() (*ast.Ident, error)
	var parseLiteral func() (ast.Expr, error)
	var parseInterp func(first lexer.Token) (ast.Expr, error)
	var parsePrimary func() (ast.Expr, error)
	var parseArgs func() ([]ast.Expr, util.Pos, error)
	var parseSuffixed func() (ast.Expr, error)
	var parseBindingList func() ([]*ast.Binding, error)
	var blockEnd func(kind lexer.TokenKind) bool
	var parseTable func() (ast.Expr, error)
	var parseTernary func() (ast.Expr, error)
	var parseExpr func(limit int) (ast.Expr, error)
	var parseOperand func() (ast.Expr, error)

	peek = func() lexer.Token {
		return in[pos]
	}
	// peekAt returns the token n positions ahead.
	// After the end, it returns the last token, which is EOF.
	peekAt = func(n int) lexer.Token {
		if pos+n >= len(in) {
			return in[len(in)-1]
		}
		return in[pos+n]
	}
	// advance returns the current token and moves to the next token.
	// It does not move past EOF.
	advance = func() lexer.Token {
		tok := in[pos]
		if tok.Kind != lexer.TokenEOF {
			pos++
		}
		prev = int(tok.End)
		return tok
	}
	// accept reads the current token only if it has the given kind.
	// It reports whether it read the token.
	accept = func(kind lexer.TokenKind) bool {
		tok := peek()
		if tok.Kind == kind {
			advance()
			return true
		}
		return false
	}
	// expect reads the current token and returns an error if its kind is not kind.
	expect = func(kind lexer.TokenKind) (*lexer.Token, error) {
		tok := peek()
		if tok.Kind != kind {
			return nil, fmt.Errorf("expected kind %q, got %q", lexer.Names[kind], lexer.Names[tok.Kind])
		}
		res := advance()
		return &res, nil
	}
	// spanOf returns the source range of tok.
	spanOf = func(tok lexer.Token) ast.Span {
		return ast.Span{
			Start: tok.Pos,
			Stop:  tok.End,
		}
	}
	// dcodeStr decodes the source text of a string literal into its value.
	// It applies the escapes in a quoted string.
	// A long string has no escapes.
	dcodeStr = func(str string) (string, error) {
		mut := strings.Clone(str)
		var out = []byte{}
		if str[0] == '"' || str[0] == '\'' {
			mut = mut[1 : len(mut)-1]
			for i := 0; i < len(mut); i++ {
				if mut[i] == '\x5c' {
					switch mut[i+1] {
					case 'n':
						out = append(out, '\n')
						i++
					case 't':
						out = append(out, '\t')
						i++
					case 'r':
						out = append(out, '\r')
						i++
					case 'a':
						out = append(out, '\a')
						i++
					case 'b':
						out = append(out, '\b')
						i++
					case 'f':
						out = append(out, '\f')
						i++
					case 'v':
						out = append(out, '\v')
						i++
					case '\\':
						out = append(out, '\\')
						i++
					case '"', '\'':
						out = append(out, mut[i+1])
						i++
					case '\n':
						out = append(out, '\n')
						i++
					case '\r':
						out = append(out, '\n')
						i++
						if i+1 < len(mut) && mut[i+1] == '\n' {
							i++
						}
					case 'z':
						i++
						for i+1 < len(mut) && strings.IndexByte(" \t\n\r\v\f", mut[i+1]) >= 0 {
							i++
						}
					case '0', '1', '2', '3', '4', '5', '6', '7', '8', '9':
						end := i + 1
						for end < len(mut) && end < i+4 && mut[end] >= '0' && mut[end] <= '9' {
							end++
						}
						n, err := strconv.ParseUint(mut[i+1:end], 10, 8)
						if err != nil {
							return "", fmt.Errorf("escape \\%s is bigger than 255", mut[i+1:end])
						}
						out = append(out, byte(n))
						i = end - 1
					case 'x':
						if i+4 > len(mut) {
							return "", fmt.Errorf("\\x needs two hex digits")
						}
						n, err := strconv.ParseUint(mut[i+2:i+4], 16, 8)
						if err != nil {
							return "", fmt.Errorf("\\x needs two hex digits, got %q", mut[i+2:i+4])
						}
						out = append(out, byte(n))
						i += 3
					case 'u':
						if i+2 >= len(mut) || mut[i+2] != '{' {
							return "", fmt.Errorf("\\u must be followed by {")
						}
						end := strings.IndexByte(mut[i+3:], '}')
						if end < 0 {
							return "", fmt.Errorf("\\u{ is missing its closing }")
						}
						digits := mut[i+3 : i+3+end]
						n, err := strconv.ParseUint(digits, 16, 32)
						if err != nil || n > unicode.MaxRune {
							return "", fmt.Errorf("invalid code point \\u{%s}", digits)
						}
						out = utf8.AppendRune(out, rune(n))
						i += 3 + end
					default:
						// Luau keeps the character after an unknown escape such as \q. This code does the same.
						out = append(out, mut[i+1])
						i++
					}
				} else {
					out = append(out, mut[i])
				}
			}
			return string(out), nil
		}
		// A long string has the form [==[ ... ]==].
		// The level is the number of = signs.
		// Each bracket is the level plus the two [ or ] characters.
		lvl := strings.IndexByte(mut[1:], '[')
		mut = mut[lvl+2 : len(mut)-lvl-2]
		// A newline directly after the opening bracket is not part of the string.
		if strings.HasPrefix(mut, "\r\n") {
			mut = mut[2:]
		} else if strings.HasPrefix(mut, "\n") || strings.HasPrefix(mut, "\r") {
			mut = mut[1:]
		}
		return mut, nil
	}
	// parseName reads one identifier.
	parseName = func() (*ast.Ident, error) {
		tok, err := expect(lexer.TokenIdent)
		if err != nil {
			return nil, err
		}
		ident := ast.Ident{
			Span: spanOf(*tok),
			Name: tok.Text,
		}
		return &ident, nil
	}
	// parseLiteral reads nil, true, false, a number, a string, "..." or an interpolated string.
	parseLiteral = func() (ast.Expr, error) {
		tok := peek()
		advance()
		span := spanOf(tok)
		switch tok.Kind {
		case lexer.KeywordNil:
			return &ast.Nil{Span: span}, nil
		case lexer.KeywordTrue:
			return &ast.Bool{Span: span, Value: true}, nil
		case lexer.KeywordFalse:
			return &ast.Bool{Span: span, Value: false}, nil
		case lexer.TokenNumber:
			return &ast.Number{Span: span, Raw: tok.Text}, nil
		case lexer.TokenString:
			str, err := dcodeStr(tok.Text)
			if err != nil {
				return nil, err
			}
			return &ast.String{Span: span, Value: str}, nil
		case lexer.PunctEllipsis:
			return &ast.Vararg{Span: span}, nil
		case lexer.TokenInterpSimple, lexer.TokenInterpBegin:
			return parseInterp(tok)
		default:
			return nil, fmt.Errorf("expected an expression, got <%q>", tok.Text)
		}
	}
	// parseInterp reads an interpolated string.
	// first is the first token, which the caller already read.
	// The forms are `text` alone, or `text{ expr }text{ expr }text`.
	parseInterp = func(first lexer.Token) (ast.Expr, error) {
		// part decodes the text between the delimiters of tok.
		// The start delimiter is ` or }. The end delimiter is { or `.
		// The escapes are the same as in "...".
		part := func(tok lexer.Token) (string, error) {
			return dcodeStr(`"` + tok.Text[1:len(tok.Text)-1] + `"`)
		}
		text, err := part(first)
		if err != nil {
			return nil, err
		}
		interp := &ast.Interp{Span: spanOf(first), Parts: []string{text}}
		for tok := first; tok.Kind != lexer.TokenInterpSimple && tok.Kind != lexer.TokenInterpEnd; {
			x, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			interp.Exprs = append(interp.Exprs, x)
			tok = peek()
			if tok.Kind != lexer.TokenInterpMid && tok.Kind != lexer.TokenInterpEnd {
				return nil, fmt.Errorf("expected } to end the expression in an interpolated string, got %q", tok.Text)
			}
			advance()
			if text, err = part(tok); err != nil {
				return nil, err
			}
			interp.Parts = append(interp.Parts, text)
			interp.Stop = tok.End
		}
		return interp, nil
	}
	// parseExpr reads an expression with precedence climbing.
	// It adds binary operators while their left priority is more than limit.
	parseExpr = func(limit int) (ast.Expr, error) {
		tok := peek()
		x, exists := unaryOps[tok.Kind]
		var left ast.Expr
		if exists {
			advance()
			operand, err := parseExpr(unaryPriority)
			if err != nil {
				return nil, err
			}
			left = &ast.Unary{
				Span: ast.Span{Start: tok.Pos, Stop: operand.End()},
				Op:   x,
				X:    operand,
			}
		} else {
			operand, err := parseOperand()
			if err != nil {
				return nil, err
			}
			left = operand
		}
		for {
			tok := peek()
			y, exists := binaryOps[tok.Kind]
			if !exists || y.left <= limit {
				return left, nil
			}
			advance()
			right, err := parseExpr(y.right)
			if err != nil {
				return nil, err
			}
			left = &ast.Binary{
				Span: ast.Span{Start: left.Pos(), Stop: right.End()},
				Op:   y.op,
				L:    left,
				R:    right,
			}
		}
	}
	// parsePrimary reads a name or an expression in parentheses.
	parsePrimary = func() (ast.Expr, error) {
		tok := peek()
		if tok.Kind == lexer.TokenIdent {
			advance()
			return &ast.Ident{Span: spanOf(tok), Name: tok.Text}, nil
		}
		if tok.Kind == lexer.PunctLParen {
			advance()
			inner, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			closing, err := expect(lexer.PunctRParen)
			if err != nil {
				return nil, err
			}
			return &ast.Paren{
				Span: ast.Span{Start: tok.Pos, Stop: closing.End},
				X:    inner,
			}, nil
		}
		return nil, fmt.Errorf("expected a name or (, got %q", tok.Text)
	}
	// parseArgs reads the arguments of a call and returns the end offset.
	// f"str" is the same as f("str"), and f{...} is the same as f({...}).
	parseArgs = func() ([]ast.Expr, util.Pos, error) {
		tok := peek()
		if tok.Kind == lexer.TokenString {
			advance()
			text, err := dcodeStr(tok.Text)
			if err != nil {
				return nil, 0, err
			}
			return []ast.Expr{&ast.String{Span: spanOf(tok), Value: text}}, tok.End, nil
		}
		if tok.Kind == lexer.PunctLBrace {
			table, err := parseTable()
			if err != nil {
				return nil, 0, err
			}
			return []ast.Expr{table}, table.End(), nil
		}
		_, err := expect(lexer.PunctLParen)
		if err != nil {
			return nil, 0, err
		}
		args := []ast.Expr{}
		if peek().Kind != lexer.PunctRParen {
			for {
				arg, err := parseExpr(0)
				if err != nil {
					return nil, 0, err
				}
				args = append(args, arg)
				if !accept(lexer.PunctComma) {
					break
				}
			}
		}
		closing, err := expect(lexer.PunctRParen)
		if err != nil {
			return nil, 0, err
		}
		return args, closing.End, nil
	}
	// parseSuffixed reads a primary expression and then each .name, [key], :method(args) and call after it.
	parseSuffixed = func() (ast.Expr, error) {
		expr, err := parsePrimary()
		if err != nil {
			return nil, err
		}
		for {
			tok := peek()
			switch tok.Kind {
			case lexer.PunctDot:
				advance()
				name, err := parseName()
				if err != nil {
					return nil, err
				}
				expr = &ast.Field{
					Span: ast.Span{Start: expr.Pos(), Stop: name.End()},
					X:    expr,
					Name: name,
				}
			case lexer.PunctLBracket:
				advance()
				key, err := parseExpr(0)
				if err != nil {
					return nil, err
				}
				closing, err := expect(lexer.PunctRBracket)
				if err != nil {
					return nil, err
				}
				expr = &ast.Index{
					Span: ast.Span{Start: expr.Pos(), Stop: closing.End},
					X:    expr,
					Key:  key,
				}
			case lexer.PunctColon:
				advance()
				method, err := parseName()
				if err != nil {
					return nil, err
				}
				args, end, err := parseArgs()
				if err != nil {
					return nil, err
				}
				expr = &ast.MethodCall{
					Span:   ast.Span{Start: expr.Pos(), Stop: end},
					Recv:   expr,
					Method: method,
					Args:   args,
				}
			case lexer.PunctLParen, lexer.TokenString, lexer.PunctLBrace:
				// The code "f" and then "(g)()" on the next line can be one call or two statements.
				// Luau does not choose, so this is an error.
				if tok.Kind == lexer.PunctLParen && tok.NewlineBefore {
					return nil, errors.New("ambiguous syntax: this looks like a call, but could be the start of a new statement")
				}
				args, end, err := parseArgs()
				if err != nil {
					return nil, err
				}
				expr = &ast.Call{
					Span: ast.Span{Start: expr.Pos(), Stop: end},
					Fn:   expr,
					Args: args,
				}
			default:
				return expr, nil
			}
		}
	}
	// parseOperand reads one operand of a binary expression.
	parseOperand = func() (ast.Expr, error) {
		tok := peek()
		var val ast.Expr
		var err error
		switch tok.Kind {
		case lexer.TokenIdent, lexer.PunctLParen:
			val, err = parseSuffixed()
		case lexer.PunctLBrace:
			val, err = parseTable()
		case lexer.KeywordIf:
			val, err = parseTernary()
		case lexer.KeywordFunction:
			advance()
			body, err := parseFuncBody()
			if err != nil {
				return nil, err
			}
			val = &ast.Func{
				Span: ast.Span{Start: tok.Pos, Stop: body.End()},
				Body: body,
			}
		}
		if err != nil {
			return nil, err
		}
		if val != nil {
			return val, nil
		}
		return parseLiteral()
	}
	// parseStatement reads one statement. The first token selects the statement type.
	parseStatement = func() (ast.Stmt, error) {
		tok := peek()
		var target ast.Stmt
		var err error
		switch tok.Kind {
		case lexer.KeywordLocal:
			target, err = parseLocal()
		case lexer.KeywordIf:
			target, err = parseIf()
		case lexer.KeywordWhile:
			target, err = parseWhile()
		case lexer.KeywordDo:
			target, err = parseDo()
		case lexer.KeywordFor:
			target, err = parseFor()
		case lexer.KeywordRepeat:
			target, err = parseRepeat()
		case lexer.KeywordFunction:
			target, err = parseFunctionDecl()
		case lexer.KeywordBreak:
			advance()
			return &ast.Break{Span: spanOf(tok)}, nil
		default:
			target, err = parseExprStatement()
		}
		if err != nil {
			return nil, err
		}
		return target, nil
	}
	// parseExprList reads one or more expressions with commas between them.
	parseExprList = func() ([]ast.Expr, error) {
		exprs := []ast.Expr{}
		initial, err := parseExpr(0)
		if err != nil {
			return nil, err
		}
		exprs = append(exprs, initial)
		for accept(lexer.PunctComma) {
			expr, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			exprs = append(exprs, expr)
		}
		return exprs, nil
	}
	// parseBinding reads a name that the code declares, and an optional type annotation.
	// The parser discards the type annotation.
	parseBinding = func() (*ast.Binding, error) {
		name, err := parseName()
		if err != nil {
			return nil, err
		}
		if peek().Kind == lexer.PunctColon {
			return nil, errors.New("type implementation coming out soon (if it does come out)")
		}
		return &ast.Binding{
			Span: ast.Span{
				Start: name.Pos(),
				Stop:  util.Pos(prev),
			},
			Name: name,
		}, nil
	}
	// parseBindingList reads one or more bindings with commas between them.
	parseBindingList = func() ([]*ast.Binding, error) {
		target, err := parseBinding()
		if err != nil {
			return nil, err
		}
		names := []*ast.Binding{
			target,
		}
		for accept(lexer.PunctComma) {
			target, err = parseBinding()
			if err != nil {
				return nil, err
			}
			names = append(names, target)
		}
		return names, nil
	}
	// blockEnd reports whether a token of this kind ends a block.
	blockEnd = func(kind lexer.TokenKind) bool {
		switch kind {
		case lexer.KeywordEnd, lexer.KeywordElse, lexer.KeywordElseIf, lexer.KeywordUntil, lexer.TokenEOF:
			return true
		default:
			return false
		}
	}
	// parseBlock reads statements until a token that ends the block.
	// A return statement must be the last statement in a block.
	parseBlock = func() (*ast.Block, error) {
		start := peek().Pos
		var stmts []ast.Stmt
		for !blockEnd(peek().Kind) {
			if peek().Kind == lexer.KeywordReturn {
				target, err := parseReturn()
				if err != nil {
					return nil, err
				}
				stmts = append(stmts, target)
				accept(lexer.PunctSemicolon)
				break
			}
			target, err := parseStatement()
			if err != nil {
				return nil, err
			}
			stmts = append(stmts, target)
			accept(lexer.PunctSemicolon)
		}
		return &ast.Block{
			Span:  ast.Span{Start: start, Stop: util.Pos(prev)},
			Stmts: stmts,
		}, nil
	}
	// parseReturn reads "return" and an optional list of values.
	parseReturn = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordReturn)
		if err != nil {
			return nil, err
		}
		vals := []ast.Expr{}
		cur := peek()
		if !blockEnd(cur.Kind) && cur.Kind != lexer.PunctSemicolon {
			vals, err = parseExprList()
			if err != nil {
				return nil, err
			}
		}
		return &ast.Return{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  util.Pos(prev),
			},
			Values: vals,
		}, nil
	}
	// parseLocal reads "local function" or a local declaration.
	parseLocal = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordLocal)
		if err != nil {
			return nil, err
		}
		if accept(lexer.KeywordFunction) {
			name, err := parseName()
			if err != nil {
				return nil, err
			}
			body, err := parseFuncBody()
			if err != nil {
				return nil, err
			}
			return &ast.LocalFunc{
				Span: ast.Span{
					Start: start.Pos,
					Stop:  body.Stop,
				},
				Name: name,
				Body: body,
			}, nil
		}
		names, err := parseBindingList()
		if err != nil {
			return nil, err
		}
		var vals []ast.Expr
		if accept(lexer.OpAssign) {
			vals, err = parseExprList()
			if err != nil {
				return nil, err
			}
		}
		return &ast.Local{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  util.Pos(prev),
			},
			Names:  names,
			Values: vals,
		}, nil
	}
	// parseDo reads "do ... end".
	parseDo = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordDo)
		if err != nil {
			return nil, err
		}
		body, err := parseBlock()
		if err != nil {
			return nil, err
		}
		finish, err := expect(lexer.KeywordEnd)
		if err != nil {
			return nil, err
		}
		return &ast.Do{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  finish.End,
			},
			Body: body,
		}, nil
	}
	// parseWhile reads "while cond do ... end".
	parseWhile = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordWhile)
		if err != nil {
			return nil, err
		}
		cond, err := parseExpr(0)
		if err != nil {
			return nil, err
		}
		_, err = expect(lexer.KeywordDo)
		if err != nil {
			return nil, err
		}
		body, err := parseBlock()
		if err != nil {
			return nil, err
		}
		finish, err := expect(lexer.KeywordEnd)
		if err != nil {
			return nil, err
		}
		return &ast.While{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  finish.End,
			},
			Cond: cond,
			Body: body,
		}, nil
	}
	// parseRepeat reads "repeat ... until cond".
	parseRepeat = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordRepeat)
		if err != nil {
			return nil, err
		}
		body, err := parseBlock()
		if err != nil {
			return nil, err
		}
		_, err = expect(lexer.KeywordUntil)
		if err != nil {
			return nil, err
		}
		cond, err := parseExpr(0)
		return &ast.Repeat{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  cond.End(),
			},
			Body: body,
			Cond: cond,
		}, nil
	}
	// parseFor reads a numeric for loop or a generic for loop.
	parseFor = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordFor)
		if err != nil {
			return nil, err
		}
		first, err := parseBinding()
		if err != nil {
			return nil, err
		}
		if accept(lexer.OpAssign) {
			from, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			_, err = expect(lexer.PunctComma)
			if err != nil {
				return nil, err
			}
			to, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			var step ast.Expr
			if accept(lexer.PunctComma) {
				step, err = parseExpr(0)
				if err != nil {
					return nil, err
				}
			}
			_, err = expect(lexer.KeywordDo)
			if err != nil {
				return nil, err
			}
			body, err := parseBlock()
			if err != nil {
				return nil, err
			}
			finish, err := expect(lexer.KeywordEnd)
			return &ast.NumericFor{
				Span: ast.Span{
					Start: start.Pos,
					Stop:  finish.End,
				},
				Var:   first,
				Start: from,
				Stop:  to,
				Step:  step,
				Body:  body,
			}, nil
		}
		vars := []*ast.Binding{first}
		for accept(lexer.PunctComma) {
			target, err := parseBinding()
			if err != nil {
				return nil, err
			}
			vars = append(vars, target)
		}
		_, err = expect(lexer.KeywordIn)
		if err != nil {
			return nil, err
		}
		exprs, err := parseExprList()
		if err != nil {
			return nil, err
		}
		_, err = expect(lexer.KeywordDo)
		if err != nil {
			return nil, err
		}
		body, err := parseBlock()
		if err != nil {
			return nil, err
		}
		finish, err := expect(lexer.KeywordEnd)
		if err != nil {
			return nil, err
		}
		return &ast.GenericFor{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  finish.End,
			},
			Vars:  vars,
			Exprs: exprs,
			Body:  body,
		}, nil
	}
	// parseIf reads an if statement with its elseif and else branches.
	parseIf = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordIf)
		if err != nil {
			return nil, err
		}
		cond, err := parseExpr(0)
		if err != nil {
			return nil, err
		}
		_, err = expect(lexer.KeywordThen)
		if err != nil {
			return nil, err
		}
		then, err := parseBlock()
		if err != nil {
			return nil, err
		}
		elseifs := []*ast.ElseIf{}
		for peek().Kind == lexer.KeywordElseIf {
			tok := advance()
			cond, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			_, err = expect(lexer.KeywordThen)
			if err != nil {
				return nil, err
			}
			body, err := parseBlock()
			if err != nil {
				return nil, err
			}
			elseifs = append(elseifs, &ast.ElseIf{
				Span: ast.Span{
					Start: tok.Pos,
					Stop:  util.Pos(prev),
				},
				Cond: cond,
				Body: body,
			})
		}
		var elseBlock *ast.Block
		if accept(lexer.KeywordElse) {
			target, err := parseBlock()
			if err != nil {
				return nil, err
			}
			elseBlock = target
		}
		finish, err := expect(lexer.KeywordEnd)
		if err != nil {
			return nil, err
		}
		return &ast.If{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  finish.End,
			},
			Cond:    cond,
			Then:    then,
			ElseIfs: elseifs,
			Else:    elseBlock,
		}, nil
	}
	// parseFunctionDecl reads "function a.b.c:d() ... end".
	parseFunctionDecl = func() (ast.Stmt, error) {
		start, err := expect(lexer.KeywordFunction)
		if err != nil {
			return nil, err
		}
		first, err := parseName()
		if err != nil {
			return nil, err
		}
		path := []*ast.Ident{first}
		for accept(lexer.PunctDot) {
			target, err := parseName()
			if err != nil {
				return nil, err
			}
			path = append(path, target)
		}
		var method *ast.Ident
		if accept(lexer.PunctColon) {
			method, err = parseName()
			if err != nil {
				return nil, err
			}
		}
		name := ast.FuncName{
			Span: ast.Span{
				Start: first.Pos(),
				Stop:  util.Pos(prev),
			},
			Path:   path,
			Method: method,
		}
		body, err := parseFuncBody()
		if err != nil {
			return nil, err
		}
		return &ast.FuncDecl{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  body.End(),
			},
			Name: &name,
			Body: body,
		}, nil
	}
	// parseFuncBody reads the parameter list and the body of a function, up to "end".
	parseFuncBody = func() (*ast.FuncBody, error) {
		open, err := expect(lexer.PunctLParen)
		vararg := false
		var params []*ast.Binding
		if peek().Kind != lexer.PunctRParen {
			for {
				if accept(lexer.PunctEllipsis) {
					vararg = true
					break
				}
				target, err := parseBinding()
				if err != nil {
					return nil, err
				}
				params = append(params, target)
				if !accept(lexer.PunctComma) {
					break
				}
			}
		}
		_, err = expect(lexer.PunctRParen)
		if err != nil {
			return nil, err
		}
		if peek().Kind == lexer.PunctColon {
			return nil, errors.New("type support not yet implemented")
		}
		body, err := parseBlock()
		if err != nil {
			return nil, err
		}
		finish, err := expect(lexer.KeywordEnd)
		if err != nil {
			return nil, err
		}
		return &ast.FuncBody{
			Span: ast.Span{
				Start: open.Pos,
				Stop:  finish.End,
			},
			Params: params,
			Vararg: vararg,
			Body:   body,
		}, nil
	}
	// parseExprStatement reads a statement that starts with an expression.
	// The result is a call, an assignment, a compound assignment or continue.
	parseExprStatement = func() (ast.Stmt, error) {
		first, err := parseSuffixed()
		if err != nil {
			return nil, err
		}
		tok := peek()
		val, ok := first.(*ast.Ident)
		which, exists := compoundOps[tok.Kind]
		// "continue" is not a reserved word in Luau.
		// It is a continue statement only when no assignment follows it.
		if ok && val.Name == "continue" && tok.Kind != lexer.OpAssign && tok.Kind != lexer.PunctComma && !exists {
			return &ast.Continue{Span: val.Span}, nil
		}
		if tok.Kind == lexer.OpAssign || tok.Kind == lexer.PunctComma {
			var targets []ast.Expr = []ast.Expr{first}
			for accept(lexer.PunctComma) {
				target, err := parseSuffixed()
				if err != nil {
					return nil, err
				}
				targets = append(targets, target)
			}
			for _, t := range targets {
				if !isAssignable(t) {
					return nil, fmt.Errorf("cannot assign to <%s>", t)
				}
			}
			_, err = expect(lexer.OpAssign)
			if err != nil {
				return nil, err
			}
			vals, err := parseExprList()
			if err != nil {
				return nil, err
			}
			return &ast.Assign{
				Span: ast.Span{
					Start: first.Pos(),
					Stop:  util.Pos(prev),
				},
				Targets: targets,
				Values:  vals,
			}, nil
		}
		if exists {
			if !isAssignable(first) {
				return nil, fmt.Errorf("cannot assign to <%s>", first)
			}
			advance()
			value, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			return &ast.CompoundAssign{
				Span: ast.Span{
					Start: first.Pos(),
					Stop:  value.End(),
				},
				Op:     which,
				Target: first,
				Value:  value,
			}, nil
		}
		switch first.(type) {
		case *ast.Call, *ast.MethodCall:
			return &ast.CallStmt{Span: ast.Span{Start: first.Pos(), Stop: first.End()}, Call: first}, nil
		default:
			break
		}
		return nil, fmt.Errorf("expected a statement, got %s", first)
	}
	// parseTable reads a table constructor.
	parseTable = func() (ast.Expr, error) {
		open, err := expect(lexer.PunctLBrace)
		if err != nil {
			return nil, err
		}
		var items []*ast.TableItem
		for peek().Kind != lexer.PunctRBrace {
			tok := peek()
			var item ast.TableItem
			if tok.Kind == lexer.PunctLBracket {
				advance()
				key, err := parseExpr(0)
				if err != nil {
					return nil, err
				}
				_, err = expect(lexer.PunctRBracket)
				if err != nil {
					return nil, err
				}
				_, err = expect(lexer.OpAssign)
				if err != nil {
					return nil, err
				}
				value, err := parseExpr(0)
				if err != nil {
					return nil, err
				}
				item = ast.TableItem{
					Kind:  ast.ItemKeyed,
					Key:   key,
					Value: value,
				}
			} else if tok.Kind == lexer.TokenIdent && peekAt(1).Kind == lexer.OpAssign {
				name, err := parseName()
				if err != nil {
					return nil, err
				}
				advance()
				value, err := parseExpr(0)
				if err != nil {
					return nil, err
				}
				item = ast.TableItem{
					Kind:  ast.ItemNamed,
					Name:  name,
					Value: value,
				}
			} else {
				value, err := parseExpr(0)
				if err != nil {
					return nil, err
				}
				item = ast.TableItem{Kind: ast.ItemPositional, Value: value}
			}
			item.Span = ast.Span{
				Start: tok.Pos,
				Stop:  util.Pos(prev),
			}
			items = append(items, &item)
			if !accept(lexer.PunctComma) && !accept(lexer.PunctSemicolon) {
				break
			}
		}
		c, err := expect(lexer.PunctRBrace)
		if err != nil {
			return nil, err
		}
		return &ast.Table{
			Span: ast.Span{
				Start: open.Pos,
				Stop:  c.End,
			},
			Items: items,
		}, nil
	}
	// parseTernary reads an if expression: "if a then b elseif c then d else e".
	parseTernary = func() (ast.Expr, error) {
		start, err := expect(lexer.KeywordIf)
		if err != nil {
			return nil, err
		}
		cond, err := parseExpr(0)
		if err != nil {
			return nil, err
		}
		_, err = expect(lexer.KeywordThen)
		if err != nil {
			return nil, err
		}
		then, err := parseExpr(0)
		if err != nil {
			return nil, err
		}
		var elseifs []*ast.ElseIfExpr
		for peek().Kind == lexer.KeywordElseIf {
			tok := advance()
			cond, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			_, err = expect(lexer.KeywordThen)
			if err != nil {
				return nil, err
			}
			then, err := parseExpr(0)
			if err != nil {
				return nil, err
			}
			elseifs = append(elseifs, &ast.ElseIfExpr{
				Span: ast.Span{
					Start: tok.Pos,
					Stop:  then.End(),
				},
				Cond: cond,
				Then: then,
			})
		}
		_, err = expect(lexer.KeywordElse)
		if err != nil {
			return nil, err
		}
		elseval, err := parseExpr(0)
		if err != nil {
			return nil, err
		}
		return &ast.IfExpr{
			Span: ast.Span{
				Start: start.Pos,
				Stop:  elseval.End(),
			},
			Cond:    cond,
			Then:    then,
			ElseIfs: elseifs,
			Else:    elseval,
		}, nil
	}
	// fail logs err with the token where the parser stopped.
	// The errors do not include their position.
	fail := func(err error) {
		tok := peek()
		logger.Error("parse error",
			zap.Int("pos", int(tok.Pos)),
			zap.Stringer("kind", tok.Kind),
			zap.String("token", tok.Text),
			zap.Error(err),
		)
	}
	block, err := parseBlock()
	if err != nil {
		fail(err)
		return nil, err
	}
	// A token that remains means that a statement ended too early.
	// An example is the :upper() in "s":upper().
	if _, err := expect(lexer.TokenEOF); err != nil {
		fail(err)
		return nil, err
	}
	logger.Debug("parse done", zap.Int("stmts", len(block.Stmts)))
	return block, nil
}
