package parser

import (
	"strings"
	"unicode"

	"github.com/botamochi0x12/tyrano-parser-go/types"
)

// ScenarioParser handles parsing of scenario files
type ScenarioParser struct {
	currentLine int
	tagParser   *TagParser
	options     ParserOptions
	result      *types.ParseResult
	labelMap    map[string]bool // Track labels to detect duplicates
}

// NewScenarioParser creates a new ScenarioParser with default options
func NewScenarioParser() *ScenarioParser {
	return &ScenarioParser{
		currentLine: 1,
		tagParser:   NewTagParser("false"),
		options: ParserOptions{
			KeepSpaceInParameterValue: "false",
			StrictMode:                false,
			EnableWarnings:            true,
		},
		result:   types.NewParseResult(),
		labelMap: make(map[string]bool),
	}
}

// NewScenarioParserWithOptions creates a new ScenarioParser with specified options
func NewScenarioParserWithOptions(options ParserOptions) *ScenarioParser {
	return &ScenarioParser{
		currentLine: 1,
		tagParser:   NewTagParser(options.KeepSpaceInParameterValue),
		options:     options,
		result:      types.NewParseResult(),
		labelMap:    make(map[string]bool),
	}
}

// scriptBlockTag returns the tag a trimmed line consists of when the whole
// line is one bracketed tag ([name ...]) or the "@name ..." shorthand, or nil
// if it is neither. [iscript]/[endscript] detection uses this instead of exact
// string equality so that a real parameter (e.g. [endscript stop=""],
// [iscript cond="..."]) or the @endscript shorthand is still recognized by
// tag name, and so that the parameter is kept: [endscript stop=true] halts
// the scenario, which a bare endscript element would not say.
//
// This splits the difference between the two reference implementations:
// kag.parser.js matches endscript via line_str.indexOf("endscript") != -1, a
// bare substring search that also fires inside a comment or a JS string
// literal; the TypeScript reimplementation's /^(\[endscript\s*\]|@endscript\b)/
// (tyranoscript/src/core/parser.ts:116) avoids that false-positive risk but
// doesn't match an attributed [endscript stop=""] at all, since \s*\] only
// allows whitespace before the bracket. Requiring the whole trimmed line to
// be one bracketed or "@" tag, then comparing just its first token, accepts
// the attributed form like kag.parser.js while still rejecting a stray
// "endscript" inside other text like the TypeScript version.
func (sp *ScenarioParser) scriptBlockTag(trimmedLine string) *types.ParsedTag {
	switch {
	case strings.HasPrefix(trimmedLine, "@"):
		return sp.tagParser.scanTag(trimmedLine[1:], sp.currentLine)
	case strings.HasPrefix(trimmedLine, "[") && strings.HasSuffix(trimmedLine, "]"):
		return sp.tagParser.scanTag(trimmedLine[1:len(trimmedLine)-1], sp.currentLine)
	default:
		return nil
	}
}

// trimLine trims what kag.parser.js's $.trim does: JavaScript's \s plus the
// byte order mark. Go's unicode.IsSpace differs in exactly two characters — it
// has U+0085 and lacks U+FEFF — and the missing BOM is the one that matters: a
// file saved with one would otherwise open with a text element instead of its
// first label, comment, or tag.
func trimLine(line string) string {
	return strings.TrimFunc(line, func(r rune) bool {
		return r == 0xFEFF || (r != 0x85 && unicode.IsSpace(r))
	})
}

// Parse parses scenario content and returns a ParsedScenario
func (sp *ScenarioParser) Parse(content string) (*types.ParsedScenario, error) {
	scenario, result := sp.ParseWithResult(content)

	if sp.options.StrictMode && result.HasErrors() {
		return nil, result
	}

	return scenario, nil
}

// ParseWithResult parses scenario content and returns both the ParsedScenario and ParseResult
func (sp *ScenarioParser) ParseWithResult(content string) (*types.ParsedScenario, *types.ParseResult) {
	sp.result = types.NewParseResult()
	sp.labelMap = make(map[string]bool)
	scenario := types.NewParsedScenario()
	sp.currentLine = 1
	elementIndex := 0

	lines := strings.Split(content, "\n")
	inBlockComment := false
	inScriptBlock := false
	scriptContent := []string{}
	scriptStartLine := 0

	for lineNum, line := range lines {
		sp.currentLine = lineNum + 1
		originalLine := line
		line = trimLine(line)

		// Skip empty lines
		if line == "" {
			continue
		}

		// A block comment opens and closes only on a line that is exactly
		// the delimiter, as in kag.parser.js. "/* note */" and "/* note" are
		// content: [html] and [iscript] bodies are full of such lines.
		if inBlockComment {
			if line == "*/" {
				inBlockComment = false
			}
			continue
		}

		if line == "/*" {
			inBlockComment = true
			continue
		}

		// Skip single line comments
		if strings.HasPrefix(line, ";") {
			continue
		}

		// Handle script blocks
		if inScriptBlock {
			if endTag := sp.scriptBlockTag(line); endTag != nil && endTag.Name == "endscript" {
				// End of script block
				inScriptBlock = false

				// Add script content if any
				if len(scriptContent) > 0 {
					contentTag := types.NewParsedTag("script_content", scriptStartLine+1)
					contentTag.Value = strings.Join(scriptContent, "\n")
					scenario.Elements = append(scenario.Elements, *contentTag)
					elementIndex++
				}

				scenario.Elements = append(scenario.Elements, *endTag)
				elementIndex++

				scriptContent = []string{}
				continue
			} else {
				// Collect script content
				scriptContent = append(scriptContent, originalLine)
				continue
			}
		}

		if scriptTag := sp.scriptBlockTag(line); scriptTag != nil && scriptTag.Name == "iscript" {
			// Start of script block
			inScriptBlock = true
			scriptStartLine = sp.currentLine

			scenario.Elements = append(scenario.Elements, *scriptTag)
			elementIndex++
			continue
		}

		// Handle different line types
		if strings.HasPrefix(line, "*") {
			// Label line
			tag, labelInfo := sp.parseLabelLine(line, originalLine)
			if tag != nil {
				tag.Line = sp.currentLine
				scenario.Elements = append(scenario.Elements, *tag)

				if labelInfo != nil {
					labelInfo.Line = sp.currentLine
					labelInfo.Index = elementIndex
					scenario.Labels[labelInfo.LabelName] = labelInfo
				}
				elementIndex++
			}

			// In strict mode, stop on first error
			if sp.options.StrictMode && sp.result.HasErrors() {
				break
			}
		} else if strings.HasPrefix(line, "#") {
			// Character line
			tag := sp.parseCharacterLine(line, originalLine)
			if tag != nil {
				tag.Line = sp.currentLine
				scenario.Elements = append(scenario.Elements, *tag)
				elementIndex++
			}

			// In strict mode, stop on first error
			if sp.options.StrictMode && sp.result.HasErrors() {
				break
			}
		} else if strings.HasPrefix(line, "@") {
			// Command line shorthand: @jump storage="title.ks"
			tag := sp.parseCommandLine(line, originalLine)
			if tag != nil {
				tag.Line = sp.currentLine
				scenario.Elements = append(scenario.Elements, *tag)
				elementIndex++
			}

			if sp.options.StrictMode && sp.result.HasErrors() {
				break
			}
		} else {
			// Text, bracketed tags, or both
			tags := sp.parseTextLine(line, originalLine)
			for _, tag := range tags {
				tag.Line = sp.currentLine
				scenario.Elements = append(scenario.Elements, *tag)
				elementIndex++
			}

			// In strict mode, stop on first error
			if sp.options.StrictMode && sp.result.HasErrors() {
				break
			}
		}
	}

	// Check for unmatched script blocks
	if inScriptBlock {
		sp.result.AddError(types.UnmatchedIfError, sp.currentLine, 1, "unmatched [iscript] block - missing [endscript]")
	}

	// Check for unmatched block comments
	if inBlockComment {
		sp.result.AddError(types.SyntaxError, sp.currentLine, 1, "unmatched block comment - missing */")
	}

	return scenario, sp.result
}

// parseCharacterLine parses a character line (#character:expression)
func (sp *ScenarioParser) parseCharacterLine(line, originalLine string) *types.ParsedTag {
	// Remove the # prefix
	content := strings.TrimPrefix(line, "#")
	content = strings.TrimSpace(content)

	if content == "" {
		tag := types.NewParsedTag("chara_ptext", sp.currentLine)
		tag.Parameters["name"] = ""
		tag.Parameters["face"] = ""
		return tag
	}

	// Split by colon to separate character name and expression
	parts := strings.SplitN(content, ":", 2)

	characterName := strings.TrimSpace(parts[0])
	expression := ""

	if len(parts) > 1 {
		expression = strings.TrimSpace(parts[1])
	}

	// Validate character name
	if characterName == "" {
		sp.result.AddErrorWithContext(types.SyntaxError, sp.currentLine, 1, "empty character name", originalLine)
		return nil
	}

	// Create chara_ptext tag
	tag := types.NewParsedTag("chara_ptext", sp.currentLine)
	tag.Parameters["name"] = characterName
	tag.Parameters["face"] = expression

	return tag
}

// parseCommandLine parses TyranoScript @tag shorthand as an ordinary tag.
func (sp *ScenarioParser) parseCommandLine(line, originalLine string) *types.ParsedTag {
	content := strings.TrimSpace(strings.TrimPrefix(line, "@"))
	if content == "" {
		sp.result.AddErrorWithContext(types.SyntaxError, sp.currentLine, 1, "empty command tag", originalLine)
		return nil
	}
	tag, err := sp.tagParser.ParseTag("["+content+"]", sp.currentLine)
	if err != nil {
		sp.result.AddErrorWithContext(types.MalformedTagError, sp.currentLine, 1, err.Error(), originalLine)
		return nil
	}
	return tag
}

// parseLabelLine parses a label line (*label|description)
func (sp *ScenarioParser) parseLabelLine(line, originalLine string) (*types.ParsedTag, *types.LabelInfo) {
	// Remove the * prefix
	content := strings.TrimPrefix(line, "*")
	content = strings.TrimSpace(content)

	if content == "" {
		sp.result.AddErrorWithContext(types.SyntaxError, sp.currentLine, 1, "empty label name", originalLine)
		return nil, nil
	}

	// Split by pipe to separate label name and description
	parts := strings.SplitN(content, "|", 2)

	labelName := strings.TrimSpace(parts[0])
	description := ""

	if len(parts) > 1 {
		description = strings.TrimSpace(parts[1])
	}

	// Validate label name
	if labelName == "" {
		sp.result.AddErrorWithContext(types.SyntaxError, sp.currentLine, 1, "empty label name", originalLine)
		return nil, nil
	}

	// Check for duplicate labels
	if sp.labelMap[labelName] {
		sp.result.AddErrorWithContext(types.DuplicateLabelError, sp.currentLine, 1, "duplicate label '"+labelName+"'", originalLine)
		return nil, nil
	}

	// Mark label as seen
	sp.labelMap[labelName] = true

	// Create label tag
	tag := types.NewParsedTag("label", sp.currentLine)
	tag.Value = labelName

	// Create label info
	labelInfo := types.NewLabelInfo(labelName, sp.currentLine, 0, description)

	return tag, labelInfo
}

// parseTextLine splits a line into text and bracketed tags. It is a port of
// the character loop in kag.parser.js's parseScenario, which never looks past
// the end of the line and never gives up on one:
//
//   - A tag ends at the first "]" that is outside quotes and back at depth
//     zero. Quotes are ", ' and `; a backslash does not escape them here.
//   - A tag still open at the end of the line is a tag anyway, made from
//     whatever the line held. Tags do not continue onto the next line.
//   - Outside a tag, a backslash makes the next character plain text, which is
//     how a literal "[" is written.
//   - A leading underscore is dropped. It only exists to keep the indentation
//     after it from being trimmed.
//
// Where the engine's reading is almost certainly not what the author meant,
// the reading is kept and a warning says so.
func (sp *ScenarioParser) parseTextLine(line, originalLine string) []*types.ParsedTag {
	var tags []*types.ParsedTag
	var text, tagBody string
	scanningTag := false
	depth := 0
	tagColumn := 0
	var quote rune
	escaped := false

	flushText := func() {
		if text != "" {
			textTag := types.NewParsedTag("text", sp.currentLine)
			textTag.Value = text
			tags = append(tags, textTag)
			text = ""
		}
	}
	addTag := func(body string) {
		tag := sp.tagParser.scanTag(body, sp.currentLine)
		if tag.Name == "" {
			sp.result.AddErrorWithContext(types.MalformedTagError, sp.currentLine, tagColumn, "empty tag", originalLine)
			return
		}
		tags = append(tags, tag)
	}

	for i, c := range []rune(strings.TrimPrefix(line, "_")) {
		switch {
		case scanningTag && c == ']' && quote == 0:
			depth--
			if depth > 0 {
				tagBody += string(c)
				break
			}
			scanningTag = false
			addTag(tagBody)
			tagBody = ""
		case scanningTag:
			switch {
			case c == '[' && quote == 0:
				depth++
			case c == quote:
				quote = 0
			case quote == 0 && (c == '"' || c == '\'' || c == '`'):
				quote = c
			}
			tagBody += string(c)
		case escaped:
			text += string(c)
			escaped = false
		case c == '[':
			scanningTag = true
			depth++
			tagColumn = i + 1
			flushText()
		case c == '\\':
			escaped = true
		default:
			text += string(c)
		}
	}

	// The line ended inside a tag.
	if tagBody != "" {
		if strings.HasSuffix(tagBody, "]") {
			// An open quote hid the closing bracket. The engine assumes
			// that is what happened and drops the bracket
			// (compensate_missing_quart); everything after the quote,
			// later tags included, is already part of this tag's value.
			tagBody = strings.TrimSuffix(tagBody, "]")
			sp.result.AddWarningWithContext(types.SyntaxError, sp.currentLine, tagColumn, "compensated a missing quote termination in tag", originalLine)
		} else {
			sp.result.AddWarningWithContext(types.SyntaxError, sp.currentLine, tagColumn, "tag is not closed on its line; the engine does not continue a tag onto the next line", originalLine)
		}
		addTag(tagBody)
	}
	flushText()

	return tags
}
