package loader

import (
	"maps"
	"strings"

	"github.com/botamochi0x12/tyrano-parser-go/types"
)

// Ref kinds distinguish an authored branch the player picks from plain control
// flow the engine follows on its own.
const (
	RefKindFlow   = "flow"
	RefKindChoice = "choice"
)

// maxMacroDepth bounds macro-in-macro expansion so a recursive definition
// cannot spin forever.
const maxMacroDepth = 8

// ScenarioRef is one outgoing reference found in a scenario file.
//
// Storage and Target keep whatever the script wrote, including unresolved
// runtime expressions; Label is the Target normalised for display, and Dynamic
// names the fields that are still runtime expressions rather than static values.
type ScenarioRef struct {
	From     string   `json:"from"`
	Line     int      `json:"line"`
	Tag      string   `json:"tag"`
	Kind     string   `json:"kind"`
	Storage  string   `json:"storage"`
	Target   string   `json:"target"`
	Label    string   `json:"label"`
	Text     string   `json:"text"`
	Macro    string   `json:"macro,omitempty"`
	Dynamic  []string `json:"dynamic,omitempty"`
	Resolved bool     `json:"resolved"`
	UI       bool     `json:"ui"`

	// host is the file a reference without a storage points into, when that
	// is not From: a jump or call in a macro body runs while the macro's own
	// file is the current scenario.
	host string
}

// labelFile is the scenario a reference that names no storage points into.
func (r ScenarioRef) labelFile() string {
	if r.host != "" {
		return r.host
	}
	return r.From
}

// isDynamic reports whether the named field is still a runtime expression
// rather than a value the scan could pin down.
func (r ScenarioRef) isDynamic(field string) bool {
	for _, f := range r.Dynamic {
		if f == field {
			return true
		}
	}
	return false
}

var refTags = map[string]string{
	"call":      RefKindFlow,
	"jump":      RefKindFlow,
	"link":      RefKindChoice,
	"glink":     RefKindChoice,
	"button":    RefKindChoice,
	"clickable": RefKindChoice,
	"plugin":    RefKindFlow,
	"sleepgame": RefKindFlow,
}

// ExtractRefs returns the references a scenario makes, without expanding macro
// calls. Use ExtractRefsWithMacros when a project-wide macro table is available.
func ExtractRefs(from string, scenario *types.ParsedScenario) []ScenarioRef {
	return ExtractRefsWithMacros(from, scenario, nil)
}

// ExtractRefsWithMacros returns the references a scenario makes, expanding calls
// to the macros in table so that a branch authored as [my_choice text="..."]
// reports the storage, target and text the call site actually binds.
//
// References written inside a [macro] body are not reported at the definition
// site: they are templates, and only become real branches once called.
func ExtractRefsWithMacros(from string, scenario *types.ParsedScenario, macros MacroTable) []ScenarioRef {
	if scenario == nil {
		return nil
	}
	x := &refExtractor{from: from, macros: macros, out: make([]ScenarioRef, 0)}
	x.walk(skipMacroBodies(scenario.Elements), expansion{})
	return x.out
}

// skipMacroBodies drops the tags between [macro] and [endmacro].
func skipMacroBodies(elements []types.ParsedTag) []types.ParsedTag {
	out := make([]types.ParsedTag, 0, len(elements))
	inMacro := false
	for _, tag := range elements {
		switch tag.Name {
		case "macro":
			inMacro = true
		case "endmacro":
			inMacro = false
		default:
			if !inMacro {
				out = append(out, tag)
			}
		}
	}
	return out
}

type refExtractor struct {
	from   string
	macros MacroTable
	out    []ScenarioRef
}

// expansion carries the macro call context a walk is running under. The zero
// value means "not inside a macro".
type expansion struct {
	args   map[string]string
	macro  string
	file   string // the file that defines macro: the current scenario while it runs
	line   int    // call site line, so refs point at the scenario, not the definition
	depth  int
	active map[string]bool
}

// enter returns the context for expanding one call of def made from this one.
func (e expansion) enter(tag types.ParsedTag, def *MacroDef, args map[string]string) expansion {
	line := e.line
	if line == 0 {
		line = tag.Line
	}
	active := make(map[string]bool, len(e.active)+1)
	for k := range e.active {
		active[k] = true
	}
	active[def.Name] = true
	return expansion{args: args, macro: def.Name, file: def.From, line: line, depth: e.depth + 1, active: active}
}

func (e expansion) lineOf(tag types.ParsedTag) int {
	if e.line != 0 {
		return e.line
	}
	return tag.Line
}

// walk emits a ref per reference tag in elements, expanding macro calls under
// the given context.
func (x *refExtractor) walk(elements []types.ParsedTag, e expansion) {
	for i, tag := range elements {
		if def, ok := x.macros[tag.Name]; ok && e.depth < maxMacroDepth && !e.active[tag.Name] {
			x.walk(def.Body, e.enter(tag, def, x.callArgs(tag, e.args)))
			continue
		}
		params := passAll(tag.Parameters, e.args)
		kind, ok := refTags[tag.Name]
		if !ok {
			continue
		}
		if ref, ok := x.newRef(elements, i, kind, e, params); ok {
			x.out = append(x.out, ref)
		}
	}
}

// passAll returns the parameters a tag in a macro body really has. A bare "*"
// hands it every argument of the enclosing macro call, and whatever the tag
// spells out itself wins and remains in the enclosing arguments for later tags.
func passAll(params, args map[string]string) map[string]string {
	if _, ok := params["*"]; !ok || args == nil {
		return params
	}
	for name, value := range params {
		args[name] = value
	}
	// Bind against a snapshot so Go's map iteration order cannot change a ref.
	values := maps.Clone(args)
	for name, value := range values {
		args[name], _ = bindMacroValue(value, values)
	}
	return args
}

// callArgs binds the arguments a macro call site passes, resolving any that are
// themselves placeholders from an enclosing macro. The engine restores the
// enclosing arguments when a nested call returns, so merge into a copy.
func (x *refExtractor) callArgs(tag types.ParsedTag, outer map[string]string) map[string]string {
	inherited := maps.Clone(outer)
	args := make(map[string]string, len(tag.Parameters))
	for name, value := range passAll(tag.Parameters, inherited) {
		bound, _ := bindMacroValue(value, inherited)
		args[name] = bound
	}
	return args
}

func (x *refExtractor) newRef(elements []types.ParsedTag, i int, kind string, e expansion, params map[string]string) (ScenarioRef, bool) {
	tag := elements[i]
	args := e.args
	storage, storageOK := bindMacroValue(params["storage"], args)
	target, targetOK := bindMacroValue(params["target"], args)
	if tag.Name == "plugin" {
		// The engine rewrites [plugin name=x storage=y] into a call to
		// ../others/plugin/x/y, with init.ks when no storage is given.
		name, nameOK := bindMacroValue(params["name"], args)
		if storage == "" {
			storage = "init.ks"
		}
		storage, storageOK = "../others/plugin/"+name+"/"+storage, storageOK && nameOK
	}
	if storage == "" && target == "" {
		return ScenarioRef{}, false
	}
	text, textOK := bindMacroText(choiceText(elements, i, params), args)

	dynamic := make([]string, 0, 3)
	if !storageOK {
		dynamic = append(dynamic, "storage")
	}
	if !targetOK {
		dynamic = append(dynamic, "target")
	}
	if !textOK {
		dynamic = append(dynamic, "text")
	}
	label := ""
	if targetOK {
		label = trimTarget(target)
	}
	// A jump or call runs at once, inside the macro. A choice only jumps when
	// the player picks it, after the macro has returned to its caller.
	host := ""
	if kind == RefKindFlow {
		host = e.file
	}
	return ScenarioRef{
		host:     host,
		From:     x.from,
		Line:     e.lineOf(tag),
		Tag:      tag.Name,
		Kind:     kind,
		Storage:  storage,
		Target:   target,
		Label:    label,
		Text:     text,
		Macro:    e.macro,
		Dynamic:  dynamic,
		Resolved: len(dynamic) == 0,
		UI:       kind == RefKindChoice && text == "" && (!storageOK || !targetOK),
	}, true
}

// choiceBodyEnd names the tags that close a link body. A script missing its
// [endlink] is malformed but common, so the body also stops at anything that
// plainly belongs to the scene rather than to the choice; without that, one
// broken link would swallow the narration that follows it.
var choiceBodyEnd = map[string]bool{
	"endlink":  true,
	"endglink": true,
	"label":    true,
	"s":        true,
	"p":        true,
	"l":        true,
	"cm":       true,
	"ct":       true,
}

// choiceText returns the wording a player reads on a branch: the text=
// parameter when the tag carries one, otherwise the body of a [link] pair.
func choiceText(elements []types.ParsedTag, i int, params map[string]string) string {
	if text := params["text"]; text != "" {
		return text
	}
	if elements[i].Name != "link" {
		return ""
	}
	var body strings.Builder
	for _, tag := range elements[i+1:] {
		if choiceBodyEnd[tag.Name] || refTags[tag.Name] != "" {
			break
		}
		if tag.Name == "text" {
			body.WriteString(tag.Value)
		}
	}
	return strings.TrimSpace(body.String())
}
