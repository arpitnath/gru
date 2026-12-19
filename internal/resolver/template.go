package resolver

import "strings"

type pieceKind int

const (
	literal pieceKind = iota
	reference
	dynamic
)

// piece is one part of a text: plain text, a {{reference}} or a {{$dynamic}} variable.
type piece struct {
	kind pieceKind
	text string
	name string
}

// split cuts a text into pieces. Braces that do not close, or that hold nothing or another brace, stay literal.
func split(text string) []piece {
	var pieces []piece
	for {
		open := strings.Index(text, "{{")
		if open < 0 {
			break
		}
		length := strings.Index(text[open+2:], "}}")
		if length < 0 {
			break
		}
		name := text[open+2 : open+2+length]
		end := open + 2 + length + 2
		if name == "" || strings.ContainsAny(name, "{}") {
			pieces = append(pieces, piece{kind: literal, text: text[:open+2]})
			text = text[open+2:]
			continue
		}
		if open > 0 {
			pieces = append(pieces, piece{kind: literal, text: text[:open]})
		}
		p := piece{kind: reference, text: text[open:end], name: name}
		if strings.HasPrefix(name, "$") {
			p.kind, p.name = dynamic, name[1:]
		}
		pieces = append(pieces, p)
		text = text[end:]
	}
	if text != "" {
		pieces = append(pieces, piece{kind: literal, text: text})
	}
	return pieces
}
