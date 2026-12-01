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

	// Script block state. A block opens when an iscript tag is read, wherever
	// on its line, and holds every line up to the next endscript tag.
	inScript      bool
	scriptLine    int      // the line the block's content starts on
	scriptContent []string // its lines so far, verbatim
}

// NewScenarioParser creates a new ScenarioParser with default options
func NewScenarioParser() *ScenarioParser {
	return &ScenarioParser{
		currentLine: 1,
		tagParser:   NewTagParser(keepSpaceTrimEnds),
		options: ParserOptions{
			KeepSpaceInParameterValue: keepSpaceTrimEnds,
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

// endscriptAt returns where an endscript tag starts on a trimmed line inside a
// script block, or -1 when the whole line is script.
//
// This splits the difference between the two reference implementations.
// kag.parser.js ends a block on any line that contains the word "endscript",
// a bare substring search that also fires inside a comment or a JavaScript
// string literal. The TypeScript reimplementation's
// /^(\[endscript\s*\]|@endscript\b)/ (tyranoscript/src/core/parser.ts) avoids
// that false positive but misses an attributed [endscript stop=true], and a
// tag that shares its line with code or with another tag.
//
// Looking for the tag itself — a "[" anywhere, or a leading "@", followed by
// the name endscript — accepts every form the engine does while still leaving
// the word alone in a comment.
func endscriptAt(line string) int {
	if strings.HasPrefix(line, "@") && namesEndscript(line[1:]) {
		return 0
	}
	for i := 0; i < len(line); i++ {
		if line[i] == '[' && namesEndscript(line[i+1:]) {
			return i
		}
	}
	return -1
}

// namesEndscript reports whether a tag body opens with the name endscript.
// Half-width spaces may come first: the engine skips them before a tag name.
func namesEndscript(body string) bool {
	rest, ok := strings.CutPrefix(strings.TrimLeft(body, " "), "endscript")
	return ok && (rest == "" || rest[0] == ' ' || rest[0] == ']')
}

// openScript starts a script block after an iscript tag. Whatever follows the
// tag on its own line is already script.
func (sp *ScenarioParser) openScript(rest string) {
	sp.inScript = true
	sp.scriptLine = sp.currentLine + 1
	sp.scriptContent = nil
	if strings.TrimSpace(rest) != "" {
		sp.scriptLine = sp.currentLine
		sp.scriptContent = []string{rest}
	}
	if endscriptAt(rest) >= 0 {
		sp.result.AddWarning(types.SyntaxError, sp.currentLine, 1, "[endscript] on the same line as [iscript] is read as script; the block stays open until the next endscript tag")
	}
}

// closeScript ends the script block, adding the lines it collected as one
// script_content element.
func (sp *ScenarioParser) closeScript(scenario *types.ParsedScenario) {
	if len(sp.scriptContent) > 0 {
		content := types.NewParsedTag("script_content", sp.scriptLine)
		content.Value = strings.Join(sp.scriptContent, "\n")
		scenario.Elements = append(scenario.Elements, *content)
	}
	sp.inScript = false
	sp.scriptContent = nil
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
	sp.inScript = false
	sp.scriptContent = nil
	scenario := types.NewParsedScenario()
	sp.currentLine = 1

	lines := strings.Split(content, "\n")
	inBlockComment := false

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

		// Inside a script block every line is script until one holds an
		// endscript tag. The engine leaves script mode before it reads that
		// line, so the whole line is read like any other — whatever stands
		// before the tag is text and tags, and never reaches the script.
		if sp.inScript {
			at := endscriptAt(line)
			if at < 0 {
				sp.scriptContent = append(sp.scriptContent, originalLine)
				continue
			}
			sp.closeScript(scenario)
			if at > 0 {
				sp.result.AddWarningWithContext(types.SyntaxError, sp.currentLine, 1, "what precedes [endscript] on its line is read as text and tags, not as script", originalLine)
			}
		}

		// Handle different line types
		if strings.HasPrefix(line, "*") {
			// Label line
			tag, labelInfo := sp.parseLabelLine(line, originalLine)
			if tag != nil {
				tag.Line = sp.currentLine
				if labelInfo != nil {
					labelInfo.Line = sp.currentLine
					labelInfo.Index = len(scenario.Elements)
					scenario.Labels[labelInfo.LabelName] = labelInfo
				}
				scenario.Elements = append(scenario.Elements, *tag)
			}
		} else if strings.HasPrefix(line, "#") {
			// Character line
			tag := sp.parseCharacterLine(line, originalLine)
			if tag != nil {
				tag.Line = sp.currentLine
				scenario.Elements = append(scenario.Elements, *tag)
			}
		} else if strings.HasPrefix(line, "@") {
			// Command line shorthand: @jump storage="title.ks"
			tag := sp.parseCommandLine(line, originalLine)
			if tag != nil {
				tag.Line = sp.currentLine
				scenario.Elements = append(scenario.Elements, *tag)
				if tag.Name == "iscript" {
					sp.openScript("")
				}
			}
		} else {
			// Text, bracketed tags, or both
			for _, tag := range sp.parseTextLine(line, originalLine) {
				tag.Line = sp.currentLine
				scenario.Elements = append(scenario.Elements, *tag)
			}
		}

		// In strict mode, stop on first error
		if sp.options.StrictMode && sp.result.HasErrors() {
			break
		}
	}

	// A block with no endscript is an error, but what it holds is still code.
	if sp.inScript {
		sp.closeScript(scenario)
		sp.result.AddError(types.UnmatchedIfError, sp.currentLine, 1, "unmatched [iscript] block - missing [endscript]")
	}

	// Check for unmatched block comments
	if inBlockComment {
		sp.result.AddError(types.SyntaxError, sp.currentLine, 1, "unmatched block comment - missing */")
	}

	// The engine compares only the totals, so a stray [endif] counts too.
	deepIf := 0
	for _, element := range scenario.Elements {
		switch element.Name {
		case "if":
			deepIf++
		case "endif":
			deepIf--
		}
	}
	if deepIf != 0 {
		sp.result.AddError(types.UnmatchedIfError, sp.currentLine, 1, "[if] and [endif] do not match")
	}

	return scenario, sp.result
}

// parseCharacterLine parses a character line (#name:face) into the
// chara_ptext tag it stands for. As in the engine, every such line is valid:
// "#" clears the name, "#:face" has an empty name, only the first two
// ":"-separated fields are read, and spaces around the colon stay in the
// values.
func (sp *ScenarioParser) parseCharacterLine(line, _ string) *types.ParsedTag {
	parts := strings.Split(trimLine(strings.TrimPrefix(line, "#")), ":")

	tag := types.NewParsedTag("chara_ptext", sp.currentLine)
	tag.Parameters["name"] = parts[0]
	tag.Parameters["face"] = ""
	if len(parts) > 1 {
		tag.Parameters["face"] = parts[1]
	}
	return tag
}

// parseCommandLine parses TyranoScript @tag shorthand as an ordinary tag.
func (sp *ScenarioParser) parseCommandLine(line, originalLine string) *types.ParsedTag {
	// Everything after the "@" is the tag body, read like the inside of a
	// bracketed tag: nothing is trimmed first.
	tag := sp.tagParser.scanTag(strings.TrimPrefix(line, "@"), sp.currentLine)
	if tag.Name == "" {
		sp.result.AddErrorWithContext(types.SyntaxError, sp.currentLine, 1, "empty command tag", originalLine)
		return nil
	}
	return tag
}

// parseLabelLine parses a label line (*label|description). Like the engine it
// always yields a label element: a bare "*" is a label with an empty name, and
// a duplicate stays in the element list while the first definition keeps the
// name. The returned LabelInfo is nil when the name is already taken. Only the
// first two "|"-separated fields are read.
func (sp *ScenarioParser) parseLabelLine(line, originalLine string) (*types.ParsedTag, *types.LabelInfo) {
	parts := strings.Split(strings.TrimPrefix(line, "*"), "|")
	labelName := trimLine(parts[0])
	description := ""
	if len(parts) > 1 {
		description = trimLine(parts[1])
	}

	tag := types.NewParsedTag("label", sp.currentLine)
	tag.Value = labelName

	if sp.labelMap[labelName] {
		// A repeated empty name was already reported as empty.
		if labelName != "" {
			sp.result.AddErrorWithContext(types.DuplicateLabelError, sp.currentLine, 1, "duplicate label '"+labelName+"'", originalLine)
		}
		return tag, nil
	}
	if labelName == "" {
		sp.result.AddWarningWithContext(types.SyntaxError, sp.currentLine, 1, "empty label name", originalLine)
	}
	sp.labelMap[labelName] = true

	return tag, types.NewLabelInfo(labelName, sp.currentLine, 0, description)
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
	var text, tagBody strings.Builder
	scanningTag := false
	depth := 0
	tagColumn := 0
	var quote rune
	escaped := false

	flushText := func() {
		if text.Len() > 0 {
			textTag := types.NewParsedTag("text", sp.currentLine)
			textTag.Value = text.String()
			textTag.IsEntityDisabled = true
			tags = append(tags, textTag)
			text.Reset()
		}
	}
	// addTag reports whether the tag it added opens a script block.
	addTag := func(body string) bool {
		tag := sp.tagParser.scanTag(body, sp.currentLine)
		if tag.Name == "" {
			sp.result.AddErrorWithContext(types.MalformedTagError, sp.currentLine, tagColumn, "empty tag", originalLine)
			return false
		}
		tags = append(tags, tag)
		return tag.Name == "iscript"
	}

	runes := []rune(strings.TrimPrefix(line, "_"))
	for i, c := range runes {
		switch {
		case scanningTag && c == ']' && quote == 0:
			depth--
			if depth > 0 {
				tagBody.WriteRune(c)
				break
			}
			scanningTag = false
			if addTag(tagBody.String()) {
				// The rest of the line is script, not text and tags.
				sp.openScript(string(runes[i+1:]))
				return tags
			}
			tagBody.Reset()
		case scanningTag:
			switch {
			case c == '[' && quote == 0:
				depth++
			case c == quote:
				quote = 0
			case quote == 0 && (c == '"' || c == '\'' || c == '`'):
				quote = c
			}
			tagBody.WriteRune(c)
		case escaped:
			text.WriteRune(c)
			escaped = false
		case c == '[':
			scanningTag = true
			depth++
			tagColumn = i + 1
			flushText()
		case c == '\\':
			escaped = true
		default:
			text.WriteRune(c)
		}
	}

	// The line ended inside a tag.
	if body := tagBody.String(); body != "" {
		if strings.HasSuffix(body, "]") {
			// An open quote hid the closing bracket. The engine assumes
			// that is what happened and drops the bracket
			// (compensate_missing_quart); everything after the quote,
			// later tags included, is already part of this tag's value.
			body = strings.TrimSuffix(body, "]")
			sp.result.AddWarningWithContext(types.SyntaxError, sp.currentLine, tagColumn, "compensated a missing quote termination in tag", originalLine)
		} else {
			sp.result.AddWarningWithContext(types.SyntaxError, sp.currentLine, tagColumn, "tag is not closed on its line; the engine does not continue a tag onto the next line", originalLine)
		}
		if addTag(body) {
			sp.openScript("")
		}
	}
	flushText()

	return tags
}
