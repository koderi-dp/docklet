package wslsetup

import (
	"bytes"
	"encoding/json"
	"strings"
)

// AddPluginDir returns the docker CLI's config.json with dir added to
// cliPluginsExtraDirs. Every other key keeps its value. changed is false when the
// folder is already listed; an empty input counts as an empty configuration.
func AddPluginDir(raw []byte, dir string) (out []byte, changed bool, err error) {
	cfg := map[string]json.RawMessage{}
	if len(bytes.TrimSpace(raw)) > 0 {
		if err := json.Unmarshal(raw, &cfg); err != nil {
			return nil, false, err
		}
	}
	var dirs []string
	if v, ok := cfg["cliPluginsExtraDirs"]; ok {
		if err := json.Unmarshal(v, &dirs); err != nil {
			return nil, false, err
		}
	}
	for _, d := range dirs {
		if strings.EqualFold(d, dir) {
			return raw, false, nil
		}
	}
	list, err := json.Marshal(append(dirs, dir))
	if err != nil {
		return nil, false, err
	}
	cfg["cliPluginsExtraDirs"] = list
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	enc.SetIndent("", "\t") // the docker CLI writes the file with tabs
	if err := enc.Encode(cfg); err != nil {
		return nil, false, err
	}
	return buf.Bytes(), true, nil
}
