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

// scriptBlockTagName returns the tag name of a trimmed line that is either a
// bracketed tag ([name ...]) or the "@name ..." shorthand, or "" if the line
// is neither. [iscript]/[endscript] detection uses this instead of exact
// string equality so that a real parameter (e.g. [endscript stop=""],
// [iscript cond="..."]) or the @endscript shorthand is still recognized by
// tag name.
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
func scriptBlockTagName(trimmedLine string) string {
	var content string
	switch {
	case strings.HasPrefix(trimmedLine, "@"):
		content = trimmedLine[1:]
	case strings.HasPrefix(trimmedLine, "[") && strings.HasSuffix(trimmedLine, "]"):
		content = trimmedLine[1 : len(trimmedLine)-1]
	default:
		return ""
	}

	fields := strings.Fields(content)
	if len(fields) == 0 {
		return ""
	}
	return fields[0]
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
			if scriptBlockTagName(line) == "endscript" {
				// End of script block
				inScriptBlock = false

				// Add script content if any
				if len(scriptContent) > 0 {
					contentTag := types.NewParsedTag("script_content", scriptStartLine+1)
					contentTag.Value = strings.Join(scriptContent, "\n")
					scenario.Elements = append(scenario.Elements, *contentTag)
					elementIndex++
				}

				// Add endscript tag
				endTag := types.NewParsedTag("endscript", sp.currentLine)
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

		if scriptBlockTagName(line) == "iscript" {
			// Start of script block
			inScriptBlock = true
			scriptStartLine = sp.currentLine

			// Add iscript tag
			scriptTag := types.NewParsedTag("iscript", sp.currentLine)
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
		} else if strings.Contains(line, "[") && strings.Contains(line, "]") {
			// Line with tags (mixed content)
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
		} else {
			// Plain text line
			if line != "" {
				tag := types.NewParsedTag("text", sp.currentLine)
				tag.Value = line
				scenario.Elements = append(scenario.Elements, *tag)
				elementIndex++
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

// parseTextLine parses a text line with mixed content (text and tags)
func (sp *ScenarioParser) parseTextLine(line, originalLine string) []*types.ParsedTag {
	var tags []*types.ParsedTag

	if line == "" {
		return tags
	}

	runes := []rune(line)
	i := 0

	for i < len(runes) {
		// Find next tag or end of line
		textStart := i

		// Read text until we find a tag
		for i < len(runes) && runes[i] != '[' {
			i++
		}

		// Add text content if any
		if i > textStart {
			textContent := string(runes[textStart:i])
			if textContent != "" {
				textTag := types.NewParsedTag("text", sp.currentLine)
				textTag.Value = textContent
				tags = append(tags, textTag)
			}
		}

		// If we found a tag, parse it
		if i < len(runes) && runes[i] == '[' {
			tagStart := i
			bracketDepth := 0
			inQuotes := false
			quoteChar := rune(0)

			// Find matching closing bracket
			for i < len(runes) {
				ch := runes[i]

				if !inQuotes {
					if ch == '[' {
						bracketDepth++
					} else if ch == ']' {
						bracketDepth--
						if bracketDepth == 0 {
							i++
							break
						}
					} else if ch == '"' || ch == '\'' {
						inQuotes = true
						quoteChar = ch
					}
				} else {
					if ch == quoteChar && (i == 0 || runes[i-1] != '\\') {
						inQuotes = false
						quoteChar = 0
					}
				}
				i++
			}

			// Extract and parse tag
			tagStr := string(runes[tagStart:i])

			// Check for unmatched brackets
			if bracketDepth > 0 {
				// A stray quote right before the tag's real closing "]"
				// makes the scanner above think it is still inside a
				// quoted value, so the "]" is swallowed as quoted content
				// instead of closing the tag. tagStr already ran to the
				// end of the line, so it still ends with that "]" — try
				// parsing it as-is and, on success, recover the tag with a
				// warning instead of discarding the line (matches
				// kag.parser.js's compensate_missing_quart).
				//
				// This recovery is deliberately as limited as the original:
				//   - If a second, well-formed tag follows on the same line
				//     (e.g. `[link storage="a.ks] [link storage="b.ks"]`),
				//     the runaway quote swallows everything up to the
				//     line's final "]", so the two tags merge into one and
				//     the second tag's reference is lost — with no error,
				//     only this warning. kag.parser.js has the same gap:
				//     its state machine only resettles at end of line too.
				//   - The recovered parameter value is not cleaned up: the
				//     stray quote character stays in it (e.g. storage
				//     becomes `cg.ks"` rather than `cg.ks`), so a
				//     downstream reference check can still fail to resolve
				//     it. kag.parser.js's makeParam has the same behavior —
				//     an unquoted value only ends at whitespace, so the
				//     extra quote is kept literally.
				//   Both match kag.parser.js on purpose: this parser mirrors
				//   what the real engine accepts, and a scenario the engine
				//   itself cannot cleanly interpret is not this parser's to
				//   fix up.
				if strings.HasSuffix(tagStr, "]") {
					if parsedTag, err := sp.tagParser.ParseTag(tagStr, sp.currentLine); err == nil {
						sp.result.AddWarningWithContext(types.SyntaxError, sp.currentLine, tagStart+1, "compensated a missing quote termination in tag", originalLine)
						tags = append(tags, parsedTag)
						continue
					}
				}
				sp.result.AddErrorWithContext(types.SyntaxError, sp.currentLine, tagStart+1, "unmatched opening bracket in tag", originalLine)
				continue
			}

			if parsedTag, err := sp.tagParser.ParseTag(tagStr, sp.currentLine); err == nil {
				tags = append(tags, parsedTag)
			} else {
				// Add parsing error to result
				sp.result.AddErrorWithContext(types.MalformedTagError, sp.currentLine, tagStart+1, err.Error(), originalLine)
			}
		}
	}

	return tags
}
