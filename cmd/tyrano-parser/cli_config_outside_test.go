package main

import (
	"bytes"
	"os"
	"path/filepath"
	"testing"
)

const outsideMarker = "MARKER_OUTSIDE_PROJECT"

// configLinkProject builds a project under tmp whose Config.tjs and scenario
// carry marker, then lets link rearrange it with symbolic links. It returns the
// root to pass to --project-root.
func configLinkProject(t *testing.T, link func(t *testing.T, tmp, root string)) string {
	t.Helper()
	tmp := t.TempDir()
	root := filepath.Join(tmp, "project")
	for path, content := range map[string]string{
		filepath.Join(root, "data", "system", "Config.tjs"): ";title=" + outsideMarker + "\n",
		filepath.Join(root, "data", "scenario", "first.ks"): "*start\n" + outsideMarker + "\n",
	} {
		if err := os.MkdirAll(filepath.Dir(path), 0o755); err != nil {
			t.Fatal(err)
		}
		if err := os.WriteFile(path, []byte(content), 0o644); err != nil {
			t.Fatal(err)
		}
	}
	link(t, tmp, root)
	return root
}

// moveAndLink moves from to to and leaves a symbolic link at from.
func moveAndLink(t *testing.T, from, to string) {
	t.Helper()
	if err := os.MkdirAll(filepath.Dir(to), 0o755); err != nil {
		t.Fatal(err)
	}
	if err := os.Rename(from, to); err != nil {
		t.Fatal(err)
	}
	if err := os.Symlink(to, from); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
}

type cliRun struct {
	stdout []byte
	code   int
}

func runScanAndConfig(t *testing.T, root string) map[string]cliRun {
	t.Helper()
	runs := map[string]cliRun{}
	for _, command := range []string{"scan", "config"} {
		stdout, stderr, code := runCLI(t, command, "--project-root", root)
		if len(stderr) > 0 {
			t.Errorf("%s: stderr = %s", command, stderr)
		}
		runs[command] = cliRun{stdout: bytes.ReplaceAll(stdout, []byte(root), []byte("<root>")), code: code}
	}
	return runs
}

// A project is untrusted input, so a link anywhere on the way to Config.tjs or
// a scenario — not only the file itself — must not lead the scan out of it.
// What is left out is treated the way a Config.tjs that is itself such a link
// already was.
func TestCLI_DoesNotReadThroughALinkedDirectoryOutOfTheProject(t *testing.T) {
	baseline := runScanAndConfig(t, configLinkProject(t, func(t *testing.T, tmp, root string) {
		config := filepath.Join(root, "data", "system", "Config.tjs")
		moveAndLink(t, config, filepath.Join(tmp, "outside", "Config.tjs"))
		// The scenario is not under test here; drop its marker.
		if err := os.WriteFile(filepath.Join(root, "data", "scenario", "first.ks"), []byte("*start\n"), 0o644); err != nil {
			t.Fatal(err)
		}
	}))
	for name, link := range map[string]func(t *testing.T, tmp, root string){
		"data/system links out": func(t *testing.T, tmp, root string) {
			moveAndLink(t, filepath.Join(root, "data", "system"), filepath.Join(tmp, "outside", "system"))
			if err := os.WriteFile(filepath.Join(root, "data", "scenario", "first.ks"), []byte("*start\n"), 0o644); err != nil {
				t.Fatal(err)
			}
		},
		"data links out": func(t *testing.T, tmp, root string) {
			moveAndLink(t, filepath.Join(root, "data"), filepath.Join(tmp, "outside", "data"))
		},
	} {
		runs := runScanAndConfig(t, configLinkProject(t, link))
		for command, run := range runs {
			if bytes.Contains(run.stdout, []byte(outsideMarker)) {
				t.Errorf("%s: %s read a file outside the project:\n%s", name, command, run.stdout)
			}
			if run.code != baseline[command].code {
				t.Errorf("%s: %s exit = %d, want %d as for a linked Config.tjs", name, command, run.code, baseline[command].code)
			}
		}
		if config := runs["config"].stdout; !bytes.Equal(config, baseline["config"].stdout) {
			t.Errorf("%s: config output =\n%s\nwant as for a linked Config.tjs:\n%s", name, config, baseline["config"].stdout)
		}
	}
}

// A link that stays inside the project, or a root reached through a link (as
// /tmp is on macOS), is read as before.
func TestCLI_ReadsConfigThroughALinkInsideTheProject(t *testing.T) {
	for name, link := range map[string]func(t *testing.T, tmp, root string){
		"data/system links inside": func(t *testing.T, tmp, root string) {
			moveAndLink(t, filepath.Join(root, "data", "system"), filepath.Join(root, "shared", "system"))
		},
	} {
		root := configLinkProject(t, link)
		for command, run := range runScanAndConfig(t, root) {
			if run.code != 0 || !bytes.Contains(run.stdout, []byte(outsideMarker)) {
				t.Errorf("%s: %s exit = %d, want 0 and the config read:\n%s", name, command, run.code, run.stdout)
			}
		}
	}
	root := configLinkProject(t, func(*testing.T, string, string) {})
	alias := filepath.Join(filepath.Dir(root), "alias")
	if err := os.Symlink(root, alias); err != nil {
		t.Skipf("cannot create symlinks here: %v", err)
	}
	for command, run := range runScanAndConfig(t, alias) {
		if run.code != 0 || !bytes.Contains(run.stdout, []byte(outsideMarker)) {
			t.Errorf("root through a link: %s exit = %d, want 0 and the project read:\n%s", command, run.code, run.stdout)
		}
	}
}
