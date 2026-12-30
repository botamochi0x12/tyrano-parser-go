package loader

import (
	"errors"
	"fmt"
	"io/fs"
	"os"

	"github.com/botamochi0x12/tyrano-parser-go/parser"
	"github.com/botamochi0x12/tyrano-parser-go/types"
)

// ParserForConfig returns tp set to read parameter values at the level the
// project's Config.tjs asks for, which is how the engine reads that project.
// A project without the setting keeps tp as it is.
func ParserForConfig(tp *parser.TyranoParser, config types.ConfigMap) *parser.TyranoParser {
	const key = "KeepSpaceInParameterValue"
	if !config.Has(key) {
		return tp
	}
	return tp.WithKeepSpaceInParameterValue(config.Get(key))
}

func LoadConfigFile(layout *ProjectLayout, cp *parser.ConfigParser) (types.ConfigMap, *types.ParseResult, error) {
	// A config reached through a link out of the project — the file itself or
	// any directory on the way — is not this project's to read. The Lstat
	// keeps a missing or unreadable config on the error path below.
	if _, err := os.Lstat(layout.ConfigPath); err == nil && !insideProject(layout, layout.ConfigPath) {
		return nil, nil, nil
	}
	content, err := os.ReadFile(layout.ConfigPath)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			return nil, nil, nil
		}
		return nil, nil, fmt.Errorf("loader: read config %s: %w", layout.ConfigPath, err)
	}
	config, result := cp.ParseWithResult(string(content))
	return config, result, nil
}
