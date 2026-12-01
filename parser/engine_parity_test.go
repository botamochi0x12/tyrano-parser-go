package parser

import (
	"reflect"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/botamochi0x12/tyrano-parser-go/types"
)

// These tests pin behavior to what kag.parser.js does with the same input.
// Each case was first seen as a difference between the two parsers on a real
// project, then reduced to the smallest scenario that shows it.

// describe renders elements one per string so a table can state the expected
// parse compactly: "text:こんにちは", "*start", "bg storage=room.jpg".
func describe(scenario *types.ParsedScenario) []string {
	out := make([]string, 0, len(scenario.Elements))
	for _, e := range scenario.Elements {
		switch e.Name {
		case "text":
			out = append(out, "text:"+e.Value)
		case "script_content":
			out = append(out, "script:"+e.Value)
		case "label":
			out = append(out, "*"+e.Value)
		default:
			keys := make([]string, 0, len(e.Parameters))
			for k := range e.Parameters {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			parts := []string{e.Name}
			for _, k := range keys {
				parts = append(parts, k+"="+e.Parameters[k])
			}
			out = append(out, strings.Join(parts, " "))
		}
	}
	return out
}

func assertParse(t *testing.T, src string, want []string) *types.ParseResult {
	t.Helper()
	scenario, result := NewScenarioParser().ParseWithResult(src)
	if got := describe(scenario); !reflect.DeepEqual(got, want) {
		t.Errorf("parse of %q\n got: %q\nwant: %q", src, got, want)
	}
	return result
}

// bom is the UTF-8 byte order mark Windows editors put at the start of a file.
const bom = "\xef\xbb\xbf"

func TestEngineParity_ByteOrderMark(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"label on the first line", bom + "*start\nhello", []string{"*start", "text:hello"}},
		{"comment on the first line", bom + ";comment\nhello", []string{"text:hello"}},
		{"tag on the first line", bom + "[cm]", []string{"cm"}},
		{"blank first line", bom + "\r\nhello", []string{"text:hello"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertParse(t, tt.src, tt.want)
		})
	}
}

// Only a line that is exactly "/*" opens a block comment and only a line that
// is exactly "*/" closes it. Anything else is ordinary content, which is how
// CSS and JavaScript comments inside [html] and [iscript] survive.
func TestEngineParity_BlockCommentDelimiters(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"delimiters alone on their lines", "/*\nhidden\n*/\nshown", []string{"text:shown"}},
		{"one-line comment is text", "/* note */\nshown", []string{"text:/* note */", "text:shown"}},
		{"opener with trailing text is text", "/* note\nshown", []string{"text:/* note", "text:shown"}},
		{"closer with leading text does not close", "/*\nhidden */\nstill hidden\n*/\nshown", []string{"text:shown"}},
		{"closer with trailing text does not close", "/*\n*/ hidden\n*/\nshown", []string{"text:shown"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertParse(t, tt.src, tt.want)
		})
	}
}

// The expected values below are what kag.parser.js's makeTag returns for the
// same tag. Several look wrong on purpose: the engine accepts every one of
// these without complaint, so a scenario that ships with them runs this way.
func TestEngineParity_TagParameters(t *testing.T) {
	type pm = map[string]string
	tests := []struct {
		name       string
		tag        string
		wantName   string
		wantParams pm
	}{
		{"unquoted value may contain an equals sign", `[text value=hello=world]`, "text", pm{"value": "hello=world"}},
		{"unquoted value may contain quotes", `[eval exp=sf.name="太郎"]`, "eval", pm{"exp": `sf.name="太郎"`}},
		{"missing value is empty", `[text value=]`, "text", pm{"value": ""}},
		{"quote left open runs to the end of the tag", `[call storage="chapter2.ks]`, "call", pm{"storage": "chapter2.ks"}},
		{"spaces before the equals sign", `[bg storage   =room.jpg]`, "bg", pm{"storage": "room.jpg"}},
		{"spaces around the equals sign", `[a x = "1"]`, "a", pm{"x": "1"}},
		{"bare parameter then a valued one", `[bg time storage=room.jpg]`, "bg", pm{"time": "", "storage": "room.jpg"}},
		{"pass-all asterisk", `[bg * time=1000]`, "bg", pm{"*": "", "time": "1000"}},
		{"space before the tag name", `[ bg storage=room.jpg]`, "bg", pm{"storage": "room.jpg"}},
		{"backquoted value", "[ptext text=`a b` x=1]", "ptext", pm{"text": "a b", "x": "1"}},
		{"quoted values need no space between them", `[a x="y"z="w"]`, "a", pm{"x": "y", "z": "w"}},
		{"second quoted string becomes a parameter name", `[a x="p" "q"]`, "a", pm{"x": "p", `"q"`: ""}},
		{"escaped quotes inside a quoted value", `[text value="Say \"Hello\" to the world"]`, "text", pm{"value": `Say "Hello" to the world`}},
		{"backslash escapes the space ending an unquoted value", `[a storage=a\ b.png]`, "a", pm{"storage": "a b.png"}},
		{"backslash opening an unquoted value is literal", `[a x=\q y=1]`, "a", pm{"x": `\q`, "y": "1"}},
		{"backslash in a quoted value swallows its closing quote", `[a x="1\2" y="3"]`, "a", pm{"x": `12" y=`, `3"`: ""}},
		{"only a half-width space separates: tab", "[bg\tstorage=a.jpg]", "bg\tstorage=a.jpg", pm{}},
		{"only a half-width space separates: full-width space", `[a x=1　y=2]`, "a", pm{"x": "1　y=2"}},
		{"value without a name is dropped at the end of the tag", `[a =b]`, "a", pm{}},
		{"expression split by stray quotes", `[if exp="'%role' == 'none'"||"'%role' == ''"]`, "if", pm{"exp": "'%role' == 'none'", `||"'%role'`: "=", `''"`: ""}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, err := NewTagParser("false").ParseTag(tt.tag, 1)
			if err != nil {
				t.Fatalf("ParseTag(%q) error: %v", tt.tag, err)
			}
			if tag.Name != tt.wantName {
				t.Errorf("name = %q, want %q", tag.Name, tt.wantName)
			}
			if !reflect.DeepEqual(tag.Parameters, tt.wantParams) {
				t.Errorf("parameters = %q, want %q", tag.Parameters, tt.wantParams)
			}
		})
	}
}

func TestEngineParity_TextAndTagsOnALine(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"leading underscore only protects the indentation after it", "_　indented[l][r]", []string{"text:　indented", "l", "r"}},
		{"only one leading underscore is dropped", "__double", []string{"text:_double"}},
		{"backslash keeps a bracket as text", `text\[not a tag\] end`, []string{"text:text[not a tag] end"}},
		{"doubled backslash is one backslash", `back\\slash`, []string{`text:back\slash`}},
		{"backslash at the end of a line is dropped", `trailing\`, []string{"text:trailing"}},
		{"tag left open at the end of a line is still a tag", "[button", []string{"button"}},
		{"tag left open keeps the parameters on its line", `[chara_show name="yuko"`, []string{"chara_show name=yuko"}},
		{"open tag after closed ones", "a[b]c[d", []string{"text:a", "b", "text:c", "d"}},
		{"lone opening bracket yields nothing", "[", []string{}},
		{"text before a lone opening bracket", "text [", []string{"text:text "}},
		{"closing bracket alone is text", "]", []string{"text:]"}},
		{"stray closing bracket inside text", "a]b", []string{"text:a]b"}},
		{"open quote swallows the closing bracket", `[call storage="chapter2.ks]`, []string{"call storage=chapter2.ks"}},
		{"open quote merges the tags after it", `[link storage="a.ks] [link storage="b.ks"]`, []string{`link b.ks"= storage=a.ks] [link storage=`}},
		{"nested brackets outside quotes", "[ptext text=[[x]] ]", []string{"ptext text=[[x]]"}},
		{"closing bracket inside quotes", `[eval exp="f.s = 'a]b'"]`, []string{"eval exp=f.s = 'a]b'"}},
		{"index expression without quotes", "[eval exp=f.s[0]]", []string{"eval exp=f.s[0]"}},
		{"backquote hides the other quotes", "[a x=`q\"q'q`][b]", []string{`a x=q"q'q`, "b"}},
		{"backslash does not escape a quote while finding the tag's end", `[a x="1\"][b]`, []string{`a x=1"`, "b"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result := assertParse(t, tt.src, tt.want); result.HasErrors() {
				t.Errorf("unexpected errors: %v", result.Issues)
			}
		})
	}
}

// The engine reads these without complaint, but each is almost certainly an
// authoring mistake, so the parser keeps the engine's reading and warns.
func TestEngineParity_SuspiciousTagsWarn(t *testing.T) {
	tests := []struct {
		name string
		src  string
	}{
		{"tag left open at the end of a line", "[button"},
		{"open quote swallowing the closing bracket", `[call storage="chapter2.ks]`},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			_, result := NewScenarioParser().ParseWithResult(tt.src)
			if result.HasErrors() || len(result.Issues) != 1 {
				t.Errorf("issues = %v, want exactly one warning", result.Issues)
			}
		})
	}
}

// [endscript stop=true] halts the scenario after the script runs, so losing
// the parameter changes what the scenario does.
func TestEngineParity_ScriptTagsKeepParameters(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"bracketed", "[iscript cond=\"f.a\"]\nf.b = 1;\n[endscript stop=true]", []string{"iscript cond=f.a", "script:f.b = 1;", "endscript stop=true"}},
		{"at-sign shorthand", "@iscript\nf.b = 1;\n@endscript stop=true", []string{"iscript", "script:f.b = 1;", "endscript stop=true"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertParse(t, tt.src, tt.want)
		})
	}
}

// After "@" the engine skips half-width spaces only, exactly as it does after
// "[". A tab or full-width space there is part of the tag name, which makes
// the tag one the engine does not know.
func TestEngineParity_AtSignTagName(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"half-width space after the at-sign", "@ jump target=*x", []string{"jump target=*x"}},
		{"full-width space after the at-sign", "@　jump target=*x", []string{"　jump target=*x"}},
		{"tab after the at-sign", "@\tjump target=*x", []string{"\tjump target=*x"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			assertParse(t, tt.src, tt.want)
		})
	}
}

func TestEngineParity_Labels(t *testing.T) {
	tests := []struct {
		name       string
		src        string
		want       []string
		wantLabels map[string]string // label name -> description
		wantErrors bool
	}{
		{"bare asterisk is a label with an empty name", "*\ntext", []string{"*", "text:text"}, map[string]string{"": ""}, false},
		{"empty name with a description", "*|desc", []string{"*"}, map[string]string{"": "desc"}, false},
		{"repeated bare asterisks all stay", "*\n*\n*", []string{"*", "*", "*"}, map[string]string{"": ""}, false},
		{"only the first two fields are read", "*a|b|c", []string{"*a"}, map[string]string{"a": "b"}, false},
		{"duplicate stays in the element list, first definition wins", "*a|first\n*a|second", []string{"*a", "*a"}, map[string]string{"a": "first"}, true},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scenario, result := NewScenarioParser().ParseWithResult(tt.src)
			if got := describe(scenario); !reflect.DeepEqual(got, tt.want) {
				t.Errorf("elements = %q, want %q", got, tt.want)
			}
			gotLabels := map[string]string{}
			for name, info := range scenario.Labels {
				gotLabels[name] = info.Value
			}
			if !reflect.DeepEqual(gotLabels, tt.wantLabels) {
				t.Errorf("labels = %q, want %q", gotLabels, tt.wantLabels)
			}
			if result.HasErrors() != tt.wantErrors {
				t.Errorf("HasErrors() = %v, want %v: %v", result.HasErrors(), tt.wantErrors, result.Issues)
			}
		})
	}
}

// The index of a label is its position in the element list, so it has to
// count a duplicate label that came before it.
func TestEngineParity_LabelIndexCountsDuplicates(t *testing.T) {
	scenario, _ := NewScenarioParser().ParseWithResult("*a\n*a\n*b")
	if got := scenario.Labels["b"].Index; got != 2 {
		t.Errorf("index of b = %d, want 2", got)
	}
}

func TestEngineParity_CharacterLines(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"name only", "#akane", []string{"chara_ptext face= name=akane"}},
		{"name and face", "#akane:happy", []string{"chara_ptext face=happy name=akane"}},
		{"clears the name", "#", []string{"chara_ptext face= name="}},
		{"face without a name", "#:happy", []string{"chara_ptext face=happy name="}},
		{"only the first two fields are read", "#a:b:c", []string{"chara_ptext face=b name=a"}},
		{"spaces around the colon are kept", "# akane : happy ", []string{"chara_ptext face= happy name=akane "}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result := assertParse(t, tt.src, tt.want); result.HasIssues() {
				t.Errorf("unexpected issues: %v", result.Issues)
			}
		})
	}
}

// A project's Config.tjs sets KeepSpaceInParameterValue to 1, 2 or 3, and the
// engine reads every parameter value in that project accordingly.
func TestEngineParity_KeepSpaceLevels(t *testing.T) {
	tests := []struct {
		name  string
		level string
		tag   string
		want  string
	}{
		{"1 removes every half-width space", "1", `[a x="f.close = 'iori'"]`, "f.close='iori'"},
		{"1 leaves full-width spaces inside", "1", `[a x="　全角 space　"]`, "全角space"},
		{"1 spares a backquoted value, then trims it", "1", "[a x=` f.a = 1 `]", "f.a = 1"},
		{"1 spares an escaped space ending an unquoted value", "1", `[a x=c\ d]`, "c d"},
		{"2 trims both ends", "2", `[a x=" f.a = 1 "]`, "f.a = 1"},
		{"3 keeps the value as written", "3", `[a x=" f.a = 1 "]`, " f.a = 1 "},
		{"3 turns the word undefined into an empty value", "3", `[a x=" undefined "]`, ""},
		{"2 keeps the word undefined", "2", `[a x=" undefined "]`, "undefined"},
		{"a project without the setting trims both ends", "", `[a x=" f.a = 1 "]`, "f.a = 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			tag, err := NewTagParser(tt.level).ParseTag(tt.tag, 1)
			if err != nil {
				t.Fatalf("ParseTag(%q) error: %v", tt.tag, err)
			}
			if got := tag.Parameters["x"]; got != tt.want {
				t.Errorf("x = %q, want %q", got, tt.want)
			}
		})
	}
}

// A script block starts wherever an iscript tag is read and ends at the next
// endscript tag, whatever else shares their lines. Missing either boundary
// costs the rest of the file: JavaScript read as tags, or tags read as
// JavaScript.
func TestEngineParity_ScriptBlockBoundaries(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"tag after endscript on the same line", "[iscript]\nf.a=1;\n[endscript][jump target=*x]\nafter",
			[]string{"iscript", "script:f.a=1;", "endscript", "jump target=*x", "text:after"}},
		{"iscript after another tag", "[cm][iscript]\nf.a = [1,2];\n[endscript]",
			[]string{"cm", "iscript", "script:f.a = [1,2];", "endscript"}},
		{"iscript after text", "text[iscript]\nf.a = [1,2];\n[endscript]",
			[]string{"text:text", "iscript", "script:f.a = [1,2];", "endscript"}},
		{"code after iscript on the same line", "[iscript] f.a = [1];\nf.b = [2];\n[endscript]",
			[]string{"iscript", "script: f.a = [1];\nf.b = [2];", "endscript"}},
		{"at-sign endscript with a parameter", "@iscript\nf.a = [1];\n@endscript stop=true",
			[]string{"iscript", "script:f.a = [1];", "endscript stop=true"}},
		{"the word endscript in the code is not the tag", "[iscript]\n// endscript\nvar s = 'endscripts';\n[endscript]",
			[]string{"iscript", "script:// endscript\nvar s = 'endscripts';", "endscript"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result := assertParse(t, tt.src, tt.want); result.HasIssues() {
				t.Errorf("unexpected issues: %v", result.Issues)
			}
		})
	}
}

// The engine skips half-width spaces before a tag name, so these close a
// script block like any other endscript. Missing them left the rest of the
// file inside the block.
func TestEngineParity_EndscriptWithSpaceBeforeItsName(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"bracketed", "[iscript]\nf.a=1;\n[ endscript ]\n*next", []string{"iscript", "script:f.a=1;", "endscript", "*next"}},
		{"bracketed with a parameter", "[iscript]\nf.a=1;\n[  endscript stop=true][l]", []string{"iscript", "script:f.a=1;", "endscript stop=true", "l"}},
		{"at-sign", "[iscript]\nf.a=1;\n@ endscript\nafter", []string{"iscript", "script:f.a=1;", "endscript", "text:after"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			if result := assertParse(t, tt.src, tt.want); result.HasIssues() {
				t.Errorf("unexpected issues: %v", result.Issues)
			}
		})
	}
}

// The engine leaves script mode before it reads the line that holds the
// endscript tag, so that whole line is an ordinary line: whatever stands
// before the tag is text and tags, not script. Code written there is lost to
// the script, which is why it earns a warning.
func TestEngineParity_LineHoldingEndscriptIsAnOrdinaryLine(t *testing.T) {
	tests := []struct {
		name string
		src  string
		want []string
	}{
		{"code before the tag", "[iscript]\nf.a = [1];[endscript]\nafter",
			[]string{"iscript", "text:f.a = ", "1", "text:;", "endscript", "text:after"}},
		{"escaped bracket leaves no tag but still ends the block", "[iscript]\nf.a=1;\n" + `text\[endscript]` + "\nafter[l]",
			[]string{"iscript", "script:f.a=1;", "text:text[endscript]", "text:after", "l"}},
		{"label line", "[iscript]\nf.a=1;\n*lab[endscript]\nafter[l]",
			[]string{"iscript", "script:f.a=1;", "*lab[endscript]", "text:after", "l"}},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			result := assertParse(t, tt.src, tt.want)
			if result.HasErrors() || len(result.Issues) != 1 {
				t.Errorf("issues = %v, want exactly one warning", result.Issues)
			}
		})
	}
}

// The engine reads everything after [iscript] on its line as script, an
// [endscript] there included, so a one-line block runs on to the next
// endscript tag. That is never what its author meant.
func TestEngineParity_OneLineScriptBlockDoesNotCloseItself(t *testing.T) {
	result := assertParse(t, "[iscript]f.a=1;[endscript]\nswallowed\n[endscript]",
		[]string{"iscript", "script:f.a=1;[endscript]\nswallowed", "endscript"})
	if result.HasErrors() || len(result.Issues) != 1 {
		t.Errorf("issues = %v, want exactly one warning", result.Issues)
	}
}

// A block with no endscript is an error, but the code it holds is still code.
func TestEngineParity_UnterminatedScriptKeepsItsContent(t *testing.T) {
	result := assertParse(t, "[iscript]\nf.a=1;", []string{"iscript", "script:f.a=1;"})
	if !result.HasErrors() {
		t.Error("want an error for the missing [endscript]")
	}
}

// A scenario is untrusted input and one line of it can be very long: an
// embedded image, or a whole stylesheet. Reading a line has to take time in
// proportion to its length. Built by appending a character at a time to a
// string, each of these took over ten seconds; the limit leaves a linear
// reader three orders of magnitude of room.
func TestParse_VeryLongLinesAreReadInLinearTime(t *testing.T) {
	long := strings.Repeat("あ", 200_000)
	tests := []struct {
		name string
		src  string
	}{
		{"text", long},
		{"quoted parameter value", `[ptext text="` + long + `"]`},
		{"unquoted parameter value", "[ptext text=" + long + "]"},
		{"tag name", "[" + long + "]"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			start := time.Now()
			scenario, _ := NewScenarioParser().ParseWithResult(tt.src)
			if elapsed := time.Since(start); elapsed > 2*time.Second {
				t.Errorf("took %v", elapsed)
			}
			if len(scenario.Elements) != 1 {
				t.Errorf("got %d elements, want 1", len(scenario.Elements))
			}
		})
	}
}

// The engine marks narration so that a line starting with "&" or "%" is shown
// as written instead of being evaluated. A text tag written by hand has no
// such mark, and that is the only way to tell the two apart.
func TestEngineParity_NarrationIsMarkedEntityDisabled(t *testing.T) {
	scenario, _ := NewScenarioParser().ParseWithResult("&f.name と書いた[l]\n@text val=\"&f.name\"")
	if len(scenario.Elements) != 3 {
		t.Fatalf("got %d elements, want narration, l, text tag", len(scenario.Elements))
	}
	if narration := scenario.Elements[0]; narration.Name != "text" || !narration.IsEntityDisabled {
		t.Errorf("narration = %+v, want a text element with IsEntityDisabled", narration)
	}
	if tag := scenario.Elements[2]; tag.Name != "text" || tag.IsEntityDisabled {
		t.Errorf("text tag = %+v, want a text tag without IsEntityDisabled", tag)
	}
}

func TestEngineParity_BlockCommentInsideScript(t *testing.T) {
	src := "[iscript]\n/* path */\nf.a = 1;\n[endscript]"
	scenario, _ := NewScenarioParser().ParseWithResult(src)
	if len(scenario.Elements) != 3 {
		t.Fatalf("got %d elements, want iscript, script_content, endscript", len(scenario.Elements))
	}
	if got, want := scenario.Elements[1].Value, "/* path */\nf.a = 1;"; got != want {
		t.Errorf("script content = %q, want %q", got, want)
	}
}

// The engine counts [if] up and [endif] down across a scenario and reports
// if_and_endif_do_not_match when the count does not return to zero. It only
// compares the totals, so a stray [endif] is reported as well.
func TestEngineParity_IfAndEndifMustBalance(t *testing.T) {
	cases := []struct {
		name, input string
		wantError   bool
	}{
		{"balanced", "[if exp=true]\na\n[else]\nb\n[endif]", false},
		{"nested", "@if exp=true\n[if exp=true][endif]\n@endif", false},
		{"missing endif", "[if exp=true]\na", true},
		{"stray endif", "a\n[endif]", true},
		{"inside script", "[iscript]\n[if]\n[endscript]", false},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			_, result := NewScenarioParser().ParseWithResult(c.input)
			got := false
			for _, issue := range result.Issues {
				got = got || issue.Type == types.UnmatchedIfError
			}
			if got != c.wantError {
				t.Errorf("UnmatchedIfError reported = %v, want %v (issues %v)", got, c.wantError, result.Issues)
			}
		})
	}
}
