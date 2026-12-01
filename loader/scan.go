package loader

import (
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"strings"
	"unicode/utf8"

	"github.com/botamochi0x12/tyrano-parser-go/parser"
	"github.com/botamochi0x12/tyrano-parser-go/types"
)

func ScanProject(layout *ProjectLayout, tp *parser.TyranoParser) (*types.ProjectScan, error) {
	scan := newProjectScan(layout)
	config, configResult, err := LoadConfigFile(layout, parser.NewConfigParser(false))
	if err != nil {
		return nil, fmt.Errorf("loader: scan config: %w", err)
	}
	scan.Config = config
	tp = ParserForConfig(tp, config)
	if configResult != nil {
		scan.Issues.Merge(configResult)
	}
	scenarios, walkResult, err := WalkScenarios(layout, tp)
	if err != nil {
		return nil, fmt.Errorf("loader: scan scenarios: %w", err)
	}
	scan.Scenarios = scenarios
	scan.Issues.Merge(walkResult)

	// A storage can point outside data/scenario, where the walk never looks,
	// so load what the references name until no new file turns up.
	tried := map[string]bool{}
	for rel := range scenarios {
		tried[rel] = true
	}
	found := map[string]storageFile{}
	for {
		next := unvisitedStorages(extractProjectRefs(scenarios, collectProjectMacros(scenarios)), tried)
		if len(next) == 0 {
			break
		}
		for _, storage := range next {
			tried[storage] = true
			loadStorage(layout, tp, storage, scenarios, found, scan.Issues)
		}
	}

	allRefs := extractProjectRefs(scenarios, collectProjectMacros(scenarios))
	for _, r := range allRefs {
		resolveRef(r, scenarios, found, scan.Issues)
	}
	scan.Refs = refRecords(allRefs)
	return scan, nil
}

func ResolveFrom(layout *ProjectLayout, tp *parser.TyranoParser, entrypoint string) (*types.ProjectScan, error) {
	scan := newProjectScan(layout)
	scan.Scenarios = make(map[string]*types.ParsedScenario)
	config, configResult, err := LoadConfigFile(layout, parser.NewConfigParser(false))
	if err != nil {
		return nil, fmt.Errorf("loader: resolve config: %w", err)
	}
	scan.Config = config
	tp = ParserForConfig(tp, config)
	if configResult != nil {
		scan.Issues.Merge(configResult)
	}
	startRel, err := relativizeScenario(layout, entrypoint)
	if err != nil {
		return nil, err
	}

	queue := []string{startRel}
	visited := map[string]bool{}
	found := map[string]storageFile{}
	macros := MacroTable{}
	var allRefs []ScenarioRef
	// A macro can be defined in a file loaded after its call site, so keep
	// re-extracting until the macro table stops revealing new storages.
	for {
		for len(queue) > 0 {
			rel := queue[0]
			queue = queue[1:]
			if visited[rel] {
				continue
			}
			visited[rel] = true
			key, parsed, ok := loadStorage(layout, tp, rel, scan.Scenarios, found, scan.Issues)
			if !ok {
				issue := types.NewParseError(types.MissingStorageError, 0, 0,
					fmt.Sprintf("referenced storage %q not found", rel))
				issue.WithContext("entrypoint or call chain")
				scan.Issues.AddIssue(*issue)
				continue
			}
			if !parsed {
				// The same file under another spelling of its name.
				continue
			}
			scenario := scan.Scenarios[key]
			for name, def := range CollectMacros(key, scenario) {
				macros[name] = def
			}
			queue = append(queue, unvisitedStorages(ExtractRefs(key, scenario), visited)...)
		}
		allRefs = extractProjectRefs(scan.Scenarios, macros)
		next := unvisitedStorages(allRefs, visited)
		if len(next) == 0 {
			break
		}
		queue = append(queue, next...)
	}
	for _, r := range allRefs {
		resolveRefVisited(r, scan.Scenarios, found, scan.Issues)
	}
	scan.Refs = refRecords(allRefs)
	return scan, nil
}

// storageFile is where a storage was found on disk.
type storageFile struct {
	path  string
	key   string // its name the way a walk of data/scenario keys it
	exact bool   // false when it only matched by ignoring letter case
}

// findStorage locates the scenario a storage names. The engine reads
// "./data/scenario/" + storage, so "../others/plugin/theme/config.ks" is an
// ordinary storage and "./first.ks" is first.ks.
//
// A name that matches only when letter case is ignored is still found: these
// games are built and played on Windows, where it opens. The caller warns,
// because it fails wherever file names are case-sensitive.
//
// A storage that climbs out of the project is treated as missing: a project is
// untrusted input and must not steer a scan to files beside it.
func findStorage(layout *ProjectLayout, storage string) (storageFile, bool) {
	storage = filepath.ToSlash(storage)
	lexical := filepath.Join(layout.ScenarioDir, filepath.FromSlash(storage))
	if rel, err := filepath.Rel(layout.Root, lexical); err != nil || startsWithDotDot(rel) {
		return storageFile{}, false
	}
	path, exact := layout.ScenarioDir, true
	for _, part := range strings.Split(storage, "/") {
		switch part {
		case "", ".":
			continue
		case "..":
			path = filepath.Dir(path)
			continue
		}
		name, ok := entryNamed(path, part)
		if !ok {
			return storageFile{}, false
		}
		exact = exact && name == part
		path = filepath.Join(path, name)
	}
	key, err := filepath.Rel(layout.ScenarioDir, path)
	if err != nil || !insideProject(layout, path) {
		return storageFile{}, false
	}
	return storageFile{path: path, key: filepath.ToSlash(key), exact: exact}, true
}

// entryNamed returns the entry of dir called name, preferring an exact match
// to one that differs in letter case.
func entryNamed(dir, name string) (string, bool) {
	entries, err := os.ReadDir(dir)
	if err != nil {
		return "", false
	}
	folded := ""
	for _, entry := range entries {
		if entry.Name() == name {
			return name, true
		}
		if folded == "" && strings.EqualFold(entry.Name(), name) {
			folded = entry.Name()
		}
	}
	return folded, folded != ""
}

// loadStorage makes sure the scenario a storage names is in scenarios, parsing
// it if it is not there yet, and records in found where the storage led. It
// returns the scenario's key and whether it was parsed just now.
func loadStorage(layout *ProjectLayout, tp *parser.TyranoParser, storage string, scenarios map[string]*types.ParsedScenario, found map[string]storageFile, issues *types.ParseResult) (key string, parsed, ok bool) {
	file, ok := findStorage(layout, storage)
	if !ok {
		return "", false, false
	}
	if _, loaded := scenarios[file.key]; !loaded {
		scenario, result, err := LoadScenarioFile(file.path, tp)
		if err != nil {
			return "", false, false
		}
		scenarios[file.key] = scenario
		if result != nil {
			issues.Merge(result)
		}
		parsed = true
	}
	found[filepath.ToSlash(storage)] = file
	return file.key, parsed, true
}

// storageKey returns the key of the scenario a reference's storage names,
// warning when the name on disk differs from it in letter case.
func storageKey(r ScenarioRef, found map[string]storageFile, issues *types.ParseResult) string {
	key := filepath.ToSlash(r.Storage)
	file, ok := found[key]
	if !ok {
		return key
	}
	if !file.exact {
		issue := types.NewParseWarning(types.MissingStorageError, r.Line, 1,
			fmt.Sprintf("referenced storage %q is %q on disk; it opens only where file names ignore letter case", r.Storage, file.key))
		issue.WithContext(fmt.Sprintf("from=%s tag=%s", r.From, r.Tag))
		issues.AddIssue(*issue)
	}
	return file.key
}

// collectProjectMacros merges every scenario's macro definitions. Files are
// visited in name order so a name defined twice resolves the same way on every
// run.
func collectProjectMacros(scenarios map[string]*types.ParsedScenario) MacroTable {
	out := MacroTable{}
	for _, rel := range sortedKeys(scenarios) {
		for name, def := range CollectMacros(rel, scenarios[rel]) {
			out[name] = def
		}
	}
	return out
}

// extractProjectRefs collects the refs of every scenario in name order, so the
// emitted list is stable across runs.
func extractProjectRefs(scenarios map[string]*types.ParsedScenario, macros MacroTable) []ScenarioRef {
	out := make([]ScenarioRef, 0)
	for _, rel := range sortedKeys(scenarios) {
		out = append(out, ExtractRefsWithMacros(rel, scenarios[rel], macros)...)
	}
	return out
}

func sortedKeys(scenarios map[string]*types.ParsedScenario) []string {
	keys := make([]string, 0, len(scenarios))
	for k := range scenarios {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return keys
}

// unvisitedStorages returns the statically known storages the refs name that
// have not been loaded yet.
func unvisitedStorages(refs []ScenarioRef, visited map[string]bool) []string {
	out := make([]string, 0)
	seen := map[string]bool{}
	for _, r := range refs {
		storage := filepath.ToSlash(r.Storage)
		if storage == "" || r.isDynamic("storage") || visited[storage] || seen[storage] {
			continue
		}
		seen[storage] = true
		out = append(out, storage)
	}
	return out
}

func newProjectScan(layout *ProjectLayout) *types.ProjectScan {
	return &types.ProjectScan{
		Root:      layout.Root,
		Scenarios: nil,
		Refs:      nil,
		Issues:    types.NewParseResult(),
	}
}

func resolveRef(r ScenarioRef, scenarios map[string]*types.ParsedScenario, found map[string]storageFile, issues *types.ParseResult) {
	var labelHost *types.ParsedScenario
	if r.Storage != "" {
		if r.isDynamic("storage") {
			return
		}
		host, ok := scenarios[storageKey(r, found, issues)]
		if !ok {
			issue := types.NewParseError(types.MissingStorageError, r.Line, 1,
				fmt.Sprintf("referenced storage %q not found", r.Storage))
			issue.WithContext(fmt.Sprintf("from=%s tag=%s", r.From, r.Tag))
			issues.AddIssue(*issue)
			return
		}
		labelHost = host
	} else {
		labelHost = scenarios[r.labelFile()]
	}
	// A target naming no label ("*", or none) is the top of the file.
	if r.Label == "" || labelHost == nil || r.isDynamic("target") {
		return
	}
	checkLabel(r, labelHost, scenarios, issues)
}

// checkLabel reports a reference whose label its scenario does not define.
//
// A choice that names no storage is the exception. It jumps within whichever
// scenario is waiting when the player clicks, which need not be the one that
// drew it: a title button is often drawn just before a jump to the file that
// waits, and a macro may wait for its own choice. For those, only a label that
// no loaded scenario defines is certainly wrong.
func checkLabel(r ScenarioRef, scenario *types.ParsedScenario, scenarios map[string]*types.ParsedScenario, issues *types.ParseResult) {
	if _, ok := scenario.Labels[r.Label]; ok {
		return
	}
	if r.Storage == "" && r.Kind == RefKindChoice {
		for _, other := range scenarios {
			if _, ok := other.Labels[r.Label]; ok {
				return
			}
		}
	}
	issue := types.NewParseError(types.MissingLabelError, r.Line, 1,
		fmt.Sprintf("referenced label %q not found", r.Target))
	issue.WithContext(fmt.Sprintf("from=%s tag=%s storage=%s", r.From, r.Tag, r.Storage))
	issues.AddIssue(*issue)
}

func resolveRefVisited(r ScenarioRef, scenarios map[string]*types.ParsedScenario, found map[string]storageFile, issues *types.ParseResult) {
	host := r.labelFile()
	if r.Storage != "" {
		if r.isDynamic("storage") {
			return
		}
		host = storageKey(r, found, issues)
	}
	scenario, ok := scenarios[host]
	if !ok || r.Label == "" || r.isDynamic("target") {
		return
	}
	checkLabel(r, scenario, scenarios, issues)
}

func relativizeScenario(layout *ProjectLayout, entrypoint string) (string, error) {
	if filepath.IsAbs(entrypoint) {
		rel, err := filepath.Rel(layout.ScenarioDir, entrypoint)
		if err != nil {
			return "", fmt.Errorf("loader: relativize %s: %w", entrypoint, err)
		}
		return filepath.ToSlash(rel), nil
	}
	abs, err := filepath.Abs(entrypoint)
	if err != nil {
		return "", fmt.Errorf("loader: abs %s: %w", entrypoint, err)
	}
	rel, err := filepath.Rel(layout.ScenarioDir, abs)
	if err == nil && !startsWithDotDot(rel) {
		return filepath.ToSlash(rel), nil
	}
	return filepath.ToSlash(entrypoint), nil
}

func startsWithDotDot(p string) bool {
	return p == ".." || strings.HasPrefix(filepath.ToSlash(p), "../")
}

// trimTarget returns the label name the engine looks up for a target. Its
// nextOrderWithLabel drops the first character of a target that has an
// asterisk anywhere in it, then removes one more asterisk, so "*end", "end"
// and "**end" all name the label "end".
func trimTarget(target string) string {
	if strings.Contains(target, "*") {
		_, size := utf8.DecodeRuneInString(target)
		target = target[size:]
	}
	return strings.Replace(target, "*", "", 1)
}

func refRecords(refs []ScenarioRef) []types.ScenarioRefRecord {
	out := make([]types.ScenarioRefRecord, 0, len(refs))
	for _, r := range refs {
		out = append(out, types.ScenarioRefRecord{
			From:     r.From,
			Line:     r.Line,
			Tag:      r.Tag,
			Kind:     r.Kind,
			Storage:  r.Storage,
			Target:   r.Target,
			Label:    r.Label,
			Text:     r.Text,
			Macro:    r.Macro,
			Dynamic:  r.Dynamic,
			Resolved: r.Resolved,
			UI:       r.UI,
		})
	}
	return out
}
