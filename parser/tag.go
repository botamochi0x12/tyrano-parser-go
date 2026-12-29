package parser

import (
	"fmt"
	"strings"

	"github.com/botamochi0x12/tyrano-parser-go/types"
)

// The values a project's Config.tjs gives KeepSpaceInParameterValue. Any other
// value, including a missing setting, reads like keepSpaceTrimEnds.
const (
	keepSpaceRemoveAll = "1" // drop every half-width space, unless the value is backquoted
	keepSpaceTrimEnds  = "2" // trim both ends
	keepSpaceAsWritten = "3" // keep the value as written
)

// TagParser handles parsing of individual tags and their parameters
type TagParser struct {
	keepSpaceConfig string
}

// NewTagParser creates a new TagParser. keepSpaceConfig is the project's
// KeepSpaceInParameterValue setting: "1", "2" or "3".
func NewTagParser(keepSpaceConfig string) *TagParser {
	return &TagParser{
		keepSpaceConfig: keepSpaceConfig,
	}
}

// ParseTag parses a bracketed tag string and returns a ParsedTag. The only
// inputs it rejects are ones that are not a tag at all: missing brackets, or
// nothing between them.
func (tp *TagParser) ParseTag(tagStr string, lineNum int) (*types.ParsedTag, error) {
	if !strings.HasPrefix(tagStr, "[") || !strings.HasSuffix(tagStr, "]") {
		return nil, fmt.Errorf("invalid tag format: missing brackets at line %d", lineNum)
	}
	tag := tp.scanTag(tagStr[1:len(tagStr)-1], lineNum)
	if tag.Name == "" {
		return nil, fmt.Errorf("empty tag at line %d", lineNum)
	}
	return tag, nil
}

// scanTag reads a tag body — the text between the brackets, or after "@" —
// one character at a time. It is a port of makeTag in kag.parser.js and keeps
// that function's states, because the engine's reading is the only definition
// of what a tag means: it never rejects a tag, so neither does this.
//
// What follows from reading it the engine's way:
//   - Only a half-width space separates. A tab or a full-width space is part
//     of whatever name or value it sits in.
//   - An unquoted value ends at the next space and may hold "=" or quotes.
//   - A quote left open takes the rest of the tag as its value.
//   - A backslash makes the next character literal, and from then on the
//     escape stays armed until it has consumed one terminator. So a backslash
//     anywhere in a quoted value swallows that value's closing quote.
func (tp *TagParser) scanTag(body string, lineNum int) *types.ParsedTag {
	const (
		scanningTagName = iota
		scanningParamName
		scanningEqual
		scanningStartQuote
		scanningParamValue
	)
	tag := types.NewParsedTag("", lineNum)
	state := scanningTagName
	var name, paramName, paramValue strings.Builder
	var endOfValue rune
	escaped := false

	makeParam := func() {
		value := paramValue.String()
		if tp.keepSpaceConfig != keepSpaceAsWritten {
			value = trimLine(value)
		} else if trimLine(value) == "undefined" {
			// An unbound macro argument arrives as this word. The engine
			// only manages to blank it at this level: at the others its
			// own trim puts the word back.
			value = ""
		}
		tag.Parameters[paramName.String()] = value
	}

	for _, c := range body {
		switch state {
		case scanningTagName:
			if c != ' ' {
				name.WriteRune(c)
			} else if name.Len() > 0 {
				state = scanningParamName
			}
		case scanningParamName:
			switch {
			case c == '=':
				state = scanningStartQuote
			case c != ' ':
				paramName.WriteRune(c)
			case paramName.Len() > 0:
				state = scanningEqual
			}
		case scanningEqual:
			switch c {
			case '=':
				state = scanningStartQuote
			case ' ':
			default:
				// A new name started before any "=": the previous
				// parameter was a bare flag such as "*".
				tag.Parameters[paramName.String()] = ""
				paramName.Reset()
				paramName.WriteRune(c)
				state = scanningParamName
			}
		case scanningStartQuote:
			switch c {
			case '"', '\'', '`':
				endOfValue = c
				state = scanningParamValue
			case ' ':
			default:
				endOfValue = ' '
				paramValue.WriteRune(c)
				state = scanningParamValue
			}
		case scanningParamValue:
			switch {
			case c == endOfValue && escaped:
				escaped = false
				paramValue.WriteRune(c)
			case c == endOfValue:
				makeParam()
				paramName.Reset()
				paramValue.Reset()
				state = scanningParamName
			case c == ' ' && endOfValue != '`' && tp.keepSpaceConfig == keepSpaceRemoveAll:
			case escaped:
				paramValue.WriteRune(c)
			case c == '\\':
				escaped = true
			default:
				paramValue.WriteRune(c)
			}
		}
	}
	if paramName.Len() > 0 {
		makeParam()
	}

	tag.Name = name.String()
	return tag
}
