package main

import (
	"encoding/json"
	"os"
	"path/filepath"
	"testing"
)

// A lone scenario file is still part of a project, and the engine reads it at
// the level that project's Config.tjs sets.
func TestCLI_Scenario_ReadsParametersAtItsProjectsKeepSpaceLevel(t *testing.T) {
	root := t.TempDir()
	scenario := filepath.Join(root, "data", "scenario", "first.ks")
	for path, content := range map[string]string{
		filepath.Join(root, "data", "system", "Config.tjs"): ";KeepSpaceInParameterValue=1\n",
		scenario: "[eval exp=\"f.a = 1\"]\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}

	stdout, stderr, code := runCLI(t, "scenario", scenario)
	if code != 0 {
		t.Fatalf("exit = %d, stderr = %s", code, stderr)
	}
	var got struct {
		Scenario struct {
			Elements []struct {
				Parameters map[string]string `json:"pm"`
			} `json:"array_s"`
		} `json:"scenario"`
	}
	if err := json.Unmarshal(stdout, &got); err != nil {
		t.Fatalf("invalid JSON: %v\noutput: %s", err, stdout)
	}
	if exp := got.Scenario.Elements[0].Parameters["exp"]; exp != "f.a=1" {
		t.Errorf("exp = %q, want %q", exp, "f.a=1")
	}
}
