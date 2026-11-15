package parser

import (
	"reflect"
	"sort"
	"strings"
	"testing"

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
