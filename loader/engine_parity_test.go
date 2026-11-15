package loader

import (
	"path/filepath"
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
