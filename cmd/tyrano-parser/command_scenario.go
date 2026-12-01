package main

import (
	"fmt"
	"os"
	"path/filepath"

	"github.com/botamochi0x12/tyrano-parser-go/loader"
	"github.com/botamochi0x12/tyrano-parser-go/parser"
	"github.com/botamochi0x12/tyrano-parser-go/types"
)

type scenarioOutput struct {
	Kind     string                `json:"kind"`
	Path     string                `json:"path"`
	Scenario *types.ParsedScenario `json:"scenario"`
	Issues   []types.ParseIssue    `json:"issues"`
}

func runScenario(args []string) int {
	g, rest, err := parseGlobalFlags(args)
	if err != nil {
		fmt.Fprintln(os.Stderr, "scenario:", err)
		return 3
	}
	if len(rest) == 0 {
		fmt.Fprintln(os.Stderr, "scenario: file path required")
		return 3
	}
	path := rest[0]
	scenario, result, err := loader.LoadScenarioFile(path, scenarioParser(g, path))
	if err != nil {
		fmt.Fprintln(os.Stderr, "scenario:", err)
		return 2
	}
	out := scenarioOutput{
		Kind:     "scenario",
		Path:     path,
		Scenario: scenario,
		Issues:   issuesOrEmpty(result, g.quiet),
	}
	if err := renderScenario(os.Stdout, out, g.format); err != nil {
		fmt.Fprintln(os.Stderr, "scenario:", err)
		return 1
	}
	return exitCodeForResult(result, g.strict)
}

// scenarioParser returns the parser for one scenario file: set to the
// keep-space level of the project the file sits in (or --project-root names),
// and the default when there is no project or no readable config around it.
func scenarioParser(g globalFlags, path string) *parser.TyranoParser {
	tp := parser.NewDefaultTyranoParser()
	var layout *loader.ProjectLayout
	var err error
	if g.projectRoot != "" {
		layout, err = loader.LayoutFrom(g.projectRoot)
	} else {
		layout, err = loader.DiscoverRoot(filepath.Dir(path))
	}
	if err != nil {
		return tp
	}
	config, _, err := loader.LoadConfigFile(layout, parser.NewConfigParser(false))
	if err != nil {
		return tp
	}
	return loader.ParserForConfig(tp, config)
}

func renderScenario(w *os.File, out scenarioOutput, format string) error {
	if format == "report" {
		return renderScenarioReport(w, out)
	}
	return renderJSON(w, out)
}
