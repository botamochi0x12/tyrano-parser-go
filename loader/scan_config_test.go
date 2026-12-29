package loader

import (
	"path/filepath"
	"testing"

	"github.com/botamochi0x12/tyrano-parser-go/parser"
)

// keepSpaceProject is a project whose Config.tjs sets the given
// KeepSpaceInParameterValue line (or none), with one tag that shows the level.
func keepSpaceProject(t *testing.T, configLine string) *ProjectLayout {
	t.Helper()
	tmp := t.TempDir()
	writeFile(t, filepath.Join(tmp, "data", "system", "Config.tjs"), configLine+"\n")
	writeFile(t, filepath.Join(tmp, "data", "scenario", "first.ks"), "[eval exp=\"f.a = 1\"]\n")
	layout, err := LayoutFrom(tmp)
	if err != nil {
		t.Fatal(err)
	}
	return layout
}

// The engine reads a project's scenarios at the level its own Config.tjs
// sets, so a scan has to as well.
func TestScanProject_ReadsParametersAtTheProjectsKeepSpaceLevel(t *testing.T) {
	tests := []struct {
		name       string
		configLine string
		want       string
	}{
		{"level 1 drops the spaces", ";KeepSpaceInParameterValue=1", "f.a=1"},
		{"level 2 keeps the inner spaces", ";KeepSpaceInParameterValue=2", "f.a = 1"},
		{"no setting keeps the inner spaces", ";projectID=sample", "f.a = 1"},
	}
	for _, tt := range tests {
		t.Run(tt.name, func(t *testing.T) {
			layout := keepSpaceProject(t, tt.configLine)

			scan, err := ScanProject(layout, parser.NewDefaultTyranoParser())
			if err != nil {
				t.Fatal(err)
			}
			if got := scan.Scenarios["first.ks"].Elements[0].Parameters["exp"]; got != tt.want {
				t.Errorf("ScanProject: exp = %q, want %q", got, tt.want)
			}

			resolved, err := ResolveFrom(layout, parser.NewDefaultTyranoParser(), "first.ks")
			if err != nil {
				t.Fatal(err)
			}
			if got := resolved.Scenarios["first.ks"].Elements[0].Parameters["exp"]; got != tt.want {
				t.Errorf("ResolveFrom: exp = %q, want %q", got, tt.want)
			}
		})
	}
}
