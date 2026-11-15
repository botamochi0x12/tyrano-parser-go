package loader

import (
	"os"
	"path/filepath"
	"reflect"
	"sort"
	"testing"

	"github.com/botamochi0x12/tyrano-parser-go/parser"
	"github.com/botamochi0x12/tyrano-parser-go/types"
)

// These tests pin reference handling to what the engine does at runtime. Each
// case was first seen as a false report on a real project.

// scanOf scans a project made of the given scenario files, keyed by their path
// under data/scenario.
func scanOf(t *testing.T, files map[string]string) *types.ProjectScan {
	t.Helper()
	tmp := t.TempDir()
	for name, content := range files {
		writeFile(t, filepath.Join(tmp, "data", "scenario", filepath.FromSlash(name)), content)
	}
	layout, err := LayoutFrom(tmp)
	if err != nil {
		t.Fatal(err)
	}
	scan, err := ScanProject(layout, parser.NewDefaultTyranoParser())
	if err != nil {
		t.Fatal(err)
	}
	return scan
}

// nextOrderWithLabel drops the first character of a target that has an
// asterisk anywhere in it, then removes one more asterisk.
func TestEngineParity_TargetToLabelName(t *testing.T) {
	tests := []struct {
		target string
		want   string
	}{
		{"*ending", "ending"},
		{"ending", "ending"},
		{"**ending", "ending"},
		{"***ending", "*ending"},
		{"", ""},
	}
	for _, tt := range tests {
		if got := trimTarget(tt.target); got != tt.want {
			t.Errorf("trimTarget(%q) = %q, want %q", tt.target, got, tt.want)
		}
	}
}

func TestEngineParity_DoubledAsteriskTargetResolves(t *testing.T) {
	scan := scanOf(t, map[string]string{
		"first.ks": "[jump target=\"**ending\"]\n*ending\n[s]\n",
	})
	if scan.Issues.HasErrors() {
		t.Errorf("unexpected errors: %v", scan.Issues.GetErrors())
	}
}

// While a macro runs, the current scenario is the file that defines it, so a
// jump in its body that names no storage lands on a label of that file — a
// loop inside the macro is the usual reason.
func TestEngineParity_JumpInsideAMacroResolvesInTheMacrosFile(t *testing.T) {
	scan := scanOf(t, map[string]string{
		"macro.ks": "[macro name=\"restore\"]\n*point\n[jump target=point cond=\"tf.i<3\"]\n[endmacro]\n[return]\n",
		"first.ks": "[call storage=\"macro.ks\"]\n[restore]\n[s]\n",
	})
	if scan.Issues.HasErrors() {
		t.Errorf("unexpected errors: %v", scan.Issues.GetErrors())
	}
}

// A choice made in a macro is different: it jumps when the player clicks, by
// which time the macro has returned to the scenario that called it.
func TestEngineParity_ChoiceInsideAMacroResolvesInTheCallersFile(t *testing.T) {
	scan := scanOf(t, map[string]string{
		"macro.ks": "[macro name=\"sel\"]\n[glink target=%target text=%text]\n[endmacro]\n[return]\n",
		"first.ks": "[call storage=\"macro.ks\"]\n[sel target=\"*yes\" text=\"はい\"]\n[s]\n*yes\n",
	})
	if scan.Issues.HasErrors() {
		t.Errorf("unexpected errors: %v", scan.Issues.GetErrors())
	}
}

// A bare "*" on a tag in a macro body hands it every argument of the macro
// call, and anything the tag spells out itself wins.
func TestEngineParity_PassAllAsteriskCarriesTheMacroArguments(t *testing.T) {
	macros := macrosOf(t, "macro.ks", "[macro name=\"btn\"]\n[glink * color=\"blue\" target=\"*fixed\"]\n[endmacro]\n"+
		"[macro name=\"outer\"]\n[btn *]\n[endmacro]\n")
	for _, call := range []string{"btn", "outer"} {
		refs := refsWithMacros(t, "first.ks", "["+call+" storage=\"a.ks\" target=\"*ignored\" text=\"はい\"]\n", macros)
		if len(refs) != 1 {
			t.Fatalf("[%s]: got %d refs, want 1", call, len(refs))
		}
		if r := refs[0]; r.Storage != "a.ks" || r.Target != "*fixed" || r.Text != "はい" || !r.Resolved {
			t.Errorf("[%s]: ref = %+v, want storage a.ks, target *fixed, text はい, resolved", call, r)
		}
	}
}

// The engine evaluates a macro call's own parameters before the macro runs, so
// "&f.next" handed to a macro is a runtime value inside it. Read as the name of
// a file, it was reported as a scenario that does not exist.
func TestEngineParity_RuntimeArgumentStaysRuntimeInsideTheMacro(t *testing.T) {
	scan := scanOf(t, map[string]string{
		"first.ks": "[macro name=\"go\"]\n[jump storage=%storage target=&mp.target]\n[endmacro]\n" +
			"[macro name=\"outer\"]\n[go storage=%storage target=%target]\n[endmacro]\n" +
			"[go storage=&f.next target=&f.label]\n[outer storage=&f.next target=&f.label]\n",
	})
	if scan.Issues.HasErrors() {
		t.Errorf("unexpected errors: %v", scan.Issues.GetErrors())
	}
	if len(scan.Refs) != 2 {
		t.Fatalf("got %d refs, want 2", len(scan.Refs))
	}
	for _, r := range scan.Refs {
		if r.Resolved || !reflect.DeepEqual(r.Dynamic, []string{"storage", "target"}) {
			t.Errorf("ref = %+v, want storage and target both dynamic", r)
		}
	}
}

// A choice with no storage jumps within whichever scenario is waiting when the
// player clicks it, and that is not always the one that drew it. Only a label
// that exists nowhere is certainly wrong.
func TestEngineParity_StoragelessChoiceMayLandInAnotherScenario(t *testing.T) {
	tests := []struct {
		name      string
		files     map[string]string
		wantError bool
	}{
		{
			"drawn in one scenario, clicked while another waits",
			map[string]string{
				"first.ks": "[button graphic=\"start.png\" target=\"gamestart\"]\n[jump storage=\"title.ks\"]\n",
				"title.ks": "[s]\n*gamestart\n",
			},
			false,
		},
		{
			"drawn by a macro that waits for the click itself",
			map[string]string{
				"macro.ks": "[macro name=\"ask\"]\n[glink target=\"*picked\" text=\"はい\"]\n[s]\n*picked\n[endmacro]\n[return]\n",
				"first.ks": "[call storage=\"macro.ks\"]\n[ask]\n",
			},
			false,
		},
		{
			"label that no scenario defines",
			map[string]string{
				"first.ks": "[button graphic=\"start.png\" target=\"*nowhere\"]\n[s]\n",
				"other.ks": "*elsewhere\n",
			},
			true,
		},
		{
			"a jump runs at once, so its label must be in its own scenario",
			map[string]string{
				"first.ks": "[jump target=\"*elsewhere\"]\n",
				"other.ks": "*elsewhere\n",
			},
			true,
		},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			scan := scanOf(t, tt.files)
			if got := scan.Issues.HasErrors(); got != tt.wantError {
				t.Errorf("HasErrors() = %v, want %v: %v", got, tt.wantError, scan.Issues.GetErrors())
			}
		})
	}
}

// The engine reads "./data/scenario/" + storage, so a storage may climb out of
// the scenario directory. Theme plugins are reached exactly this way.
func TestEngineParity_StorageOutsideTheScenarioDirectoryIsLoaded(t *testing.T) {
	const config = "../others/plugin/theme/config.ks"
	scan := scanOf(t, map[string]string{
		"first.ks": "[button storage=\"" + config + "\" target=\"*start\"]\n[button storage=\"" + config + "\" target=\"*typo\"]\n[s]\n",
		config:     "*start\n[jump storage=\"first.ks\"]\n",
	})
	if _, ok := scan.Scenarios[config]; !ok {
		t.Fatalf("%s was not loaded: %v", config, keysOf(scan.Scenarios))
	}
	errs := scan.Issues.GetErrors()
	if len(errs) != 1 || errs[0].Type != types.MissingLabelError {
		t.Errorf("errors = %v, want only the missing *typo label", errs)
	}
}

// [plugin name=x] is a call into ../others/plugin/x/init.ks. Following it is
// what makes a plugin's macros known, and so the choices built with them.
func TestEngineParity_PluginTagCallsThePluginsScenario(t *testing.T) {
	scan := scanOf(t, map[string]string{
		"first.ks":                        "[plugin name=\"sel\"]\n[plugin name=\"extra\" storage=\"setup.ks\"]\n[sel target=\"*yes\" text=\"はい\"]\n[s]\n*yes\n",
		"../others/plugin/sel/init.ks":    "[macro name=\"sel\"]\n[glink target=%target text=%text]\n[endmacro]\n[return]\n",
		"../others/plugin/extra/setup.ks": "[return]\n",
		"../others/plugin/unused/init.ks": "[return]\n",
	})
	if scan.Issues.HasErrors() {
		t.Errorf("unexpected errors: %v", scan.Issues.GetErrors())
	}
	want := []string{"../others/plugin/extra/setup.ks", "../others/plugin/sel/init.ks", "first.ks"}
	got := keysOf(scan.Scenarios)
	sort.Strings(got)
	if !reflect.DeepEqual(got, want) {
		t.Errorf("scenarios = %v, want %v", got, want)
	}
	var plugins, choices []string
	for _, r := range scan.Refs {
		switch r.Tag {
		case "plugin":
			plugins = append(plugins, r.Kind+" "+r.Storage)
		case "glink":
			choices = append(choices, r.Macro+" "+r.Target+" "+r.Text)
		}
	}
	if want := []string{"flow ../others/plugin/sel/init.ks", "flow ../others/plugin/extra/setup.ks"}; !reflect.DeepEqual(plugins, want) {
		t.Errorf("plugin refs = %v, want %v", plugins, want)
	}
	if want := []string{"sel *yes はい"}; !reflect.DeepEqual(choices, want) {
		t.Errorf("choices = %v, want %v", choices, want)
	}
}

// [sleepgame] parks the game and moves to another scenario, usually a menu or
// a config screen that nothing else names. Without it an entrypoint scan never
// reaches that scenario.
func TestEngineParity_SleepgameMovesToItsStorage(t *testing.T) {
	tmp := t.TempDir()
	scn := filepath.Join(tmp, "data", "scenario")
	writeFile(t, filepath.Join(scn, "first.ks"), "[sleepgame storage=\"menu.ks\" target=\"*open\"]\n[sleepgame storage=\"gone.ks\"]\n[s]\n")
	writeFile(t, filepath.Join(scn, "menu.ks"), "*open\n[awakegame]\n")
	layout, err := LayoutFrom(tmp)
	if err != nil {
		t.Fatal(err)
	}
	scan, err := ResolveFrom(layout, parser.NewDefaultTyranoParser(), "first.ks")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := scan.Scenarios["menu.ks"]; !ok {
		t.Errorf("menu.ks was not reached: %v", keysOf(scan.Scenarios))
	}
	if len(scan.Refs) != 2 || scan.Refs[0].Tag != "sleepgame" || scan.Refs[0].Kind != RefKindFlow {
		t.Errorf("refs = %+v, want two sleepgame flow refs", scan.Refs)
	}
	errs := scan.Issues.GetErrors()
	if len(errs) != 1 || errs[0].Type != types.MissingStorageError {
		t.Errorf("errors = %v, want one MissingStorageError for gone.ks", errs)
	}
}

func TestEngineParity_MissingPluginIsReported(t *testing.T) {
	scan := scanOf(t, map[string]string{"first.ks": "[plugin name=\"gone\"]\n"})
	errs := scan.Issues.GetErrors()
	if len(errs) != 1 || errs[0].Type != types.MissingStorageError {
		t.Errorf("errors = %v, want one MissingStorageError", errs)
	}
}

// A storage written in another letter case than the file opens on Windows,
// where these games are built, and fails wherever names are case-sensitive.
// That is worth a warning, not the error a missing file gets.
func TestScanProject_StorageInAnotherLetterCaseIsAWarning(t *testing.T) {
	tmp := t.TempDir()
	scn := filepath.Join(tmp, "data", "scenario")
	writeFile(t, filepath.Join(scn, "first.ks"), "[call storage=\"system/_cg.ks\" target=\"*top\"]\n[call storage=\"system/_cg.ks\" target=\"*typo\"]\n")
	writeFile(t, filepath.Join(scn, "system", "_CG.ks"), "*top\n[return]\n")
	layout, err := LayoutFrom(tmp)
	if err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() (*types.ProjectScan, error){
		"ScanProject": func() (*types.ProjectScan, error) { return ScanProject(layout, parser.NewDefaultTyranoParser()) },
		"ResolveFrom": func() (*types.ProjectScan, error) {
			return ResolveFrom(layout, parser.NewDefaultTyranoParser(), "first.ks")
		},
	} {
		scan, err := run()
		if err != nil {
			t.Fatal(err)
		}
		if len(scan.Scenarios) != 2 {
			t.Errorf("%s: scenarios = %v, want the two files once each", name, keysOf(scan.Scenarios))
		}
		errs := scan.Issues.GetErrors()
		if len(errs) != 1 || errs[0].Type != types.MissingLabelError {
			t.Errorf("%s: errors = %v, want only the missing *typo label", name, errs)
		}
		warnings := scan.Issues.GetWarnings()
		if len(warnings) != 2 || warnings[0].Type != types.MissingStorageError {
			t.Errorf("%s: warnings = %v, want one letter-case warning per reference", name, warnings)
		}
	}
}

// "./second.ks" and "second.ks" are the same file.
func TestScanProject_StorageWithADotSegmentIsTheSameFile(t *testing.T) {
	scan := scanOf(t, map[string]string{
		"first.ks":  "[jump storage=\"./second.ks\" target=\"*top\"]\n",
		"second.ks": "*top\n",
	})
	if scan.Issues.HasIssues() || len(scan.Scenarios) != 2 {
		t.Errorf("issues = %v, scenarios = %v; want none and the two files once each", scan.Issues.Issues, keysOf(scan.Scenarios))
	}
}

// A project is untrusted input: a storage must not make a scan read a file
// outside the project it was pointed at.
func TestScanProject_DoesNotFollowAStorageOutOfTheProject(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "project")
	writeFile(t, filepath.Join(tmp, "outside.ks"), "*secret\n")
	writeFile(t, filepath.Join(root, "data", "scenario", "first.ks"), "[jump storage=\"../../../outside.ks\"]\n")
	layout, err := LayoutFrom(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() (*types.ProjectScan, error){
		"ScanProject": func() (*types.ProjectScan, error) { return ScanProject(layout, parser.NewDefaultTyranoParser()) },
		"ResolveFrom": func() (*types.ProjectScan, error) {
			return ResolveFrom(layout, parser.NewDefaultTyranoParser(), "first.ks")
		},
	} {
		scan, err := run()
		if err != nil {
			t.Fatal(err)
		}
		if len(scan.Scenarios) != 1 {
			t.Errorf("%s: scenarios = %v, want only first.ks", name, keysOf(scan.Scenarios))
		}
		errs := scan.Issues.GetErrors()
		if len(errs) != 1 || errs[0].Type != types.MissingStorageError {
			t.Errorf("%s: errors = %v, want one MissingStorageError", name, errs)
		}
	}
}

// A path can stay inside the project by name and still leave it through a
// symbolic link. An archive can carry such links, so neither a storage nor the
// walk of data/scenario may read through one that points outside.
func TestScanProject_DoesNotReadThroughASymlinkOutOfTheProject(t *testing.T) {
	tmp := t.TempDir()
	root := filepath.Join(tmp, "project")
	outside := filepath.Join(tmp, "outside")
	writeFile(t, filepath.Join(outside, "secret.ks"), "*secret\n")
	writeFile(t, filepath.Join(outside, "Config.tjs"), ";secret=1\n")
	writeFile(t, filepath.Join(root, "data", "system", "keep.txt"), "")
	writeFile(t, filepath.Join(root, "data", "scenario", "first.ks"),
		"[jump storage=\"link/secret.ks\"]\n[jump storage=\"../others/file.ks\"]\n")
	writeFile(t, filepath.Join(root, "data", "others", "keep.txt"), "")
	for link, target := range map[string]string{
		filepath.Join(root, "data", "scenario", "link"):     outside,
		filepath.Join(root, "data", "others", "file.ks"):    filepath.Join(outside, "secret.ks"),
		filepath.Join(root, "data", "scenario", "evil.ks"):  filepath.Join(outside, "secret.ks"),
		filepath.Join(root, "data", "system", "Config.tjs"): filepath.Join(outside, "Config.tjs"),
	} {
		if err := os.Symlink(target, link); err != nil {
			t.Skipf("cannot create symlinks here: %v", err)
		}
	}
	layout, err := LayoutFrom(root)
	if err != nil {
		t.Fatal(err)
	}
	for name, run := range map[string]func() (*types.ProjectScan, error){
		"ScanProject": func() (*types.ProjectScan, error) { return ScanProject(layout, parser.NewDefaultTyranoParser()) },
		"ResolveFrom": func() (*types.ProjectScan, error) {
			return ResolveFrom(layout, parser.NewDefaultTyranoParser(), "first.ks")
		},
	} {
		scan, err := run()
		if err != nil {
			t.Fatal(err)
		}
		if got := keysOf(scan.Scenarios); len(got) != 1 || got[0] != "first.ks" {
			t.Errorf("%s: scenarios = %v, want only first.ks", name, got)
		}
		if errs := scan.Issues.GetErrors(); len(errs) != 2 {
			t.Errorf("%s: errors = %v, want a missing storage for each link", name, errs)
		}
		if scan.Config.Has("secret") {
			t.Errorf("%s: config = %v, read through a link out of the project", name, scan.Config)
		}
	}
}

// A link that stays inside the project is an ordinary file.
func TestScanProject_FollowsASymlinkInsideTheProject(t *testing.T) {
	tmp := t.TempDir()
	scn := filepath.Join(tmp, "data", "scenario")
	writeFile(t, filepath.Join(scn, "first.ks"), "[jump storage=\"alias.ks\" target=\"*top\"]\n")
	writeFile(t, filepath.Join(tmp, "data", "shared", "real.ks"), "*top\n")
	if err := os.Symlink(filepath.Join(tmp, "data", "shared", "real.ks"), filepath.Join(scn, "alias.ks")); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	layout, err := LayoutFrom(tmp)
	if err != nil {
		t.Fatal(err)
	}
	scan, err := ScanProject(layout, parser.NewDefaultTyranoParser())
	if err != nil {
		t.Fatal(err)
	}
	if scan.Issues.HasIssues() || len(scan.Scenarios) != 2 {
		t.Errorf("issues = %v, scenarios = %v; want none and both files", scan.Issues.Issues, keysOf(scan.Scenarios))
	}
}

// A target that names no label sends the scenario to the top of the file.
func TestEngineParity_BareAsteriskTargetIsTheTopOfTheFile(t *testing.T) {
	scan := scanOf(t, map[string]string{
		"first.ks": "[jump target=\"*\"]\n[jump storage=\"other.ks\" target=\"*\"]\n",
		"other.ks": "[s]\n",
	})
	if scan.Issues.HasErrors() {
		t.Errorf("unexpected errors: %v", scan.Issues.GetErrors())
	}
}
