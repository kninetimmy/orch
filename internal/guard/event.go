package guard

import (
	"fmt"
	"path/filepath"
)

// absTargets resolves each raw write-target path a decoder extracted
// from a PreToolUse event into an absolute path. A relative path is joined
// against cwd. A missing cwd for a relative path or an empty path is an
// error: Claude and Codex use their blocking exit, while agy returns an
// explicit deny document.
func absTargets(toolName, cwd string, raw []string) ([]string, error) {
	out := make([]string, 0, len(raw))
	for _, p := range raw {
		if p == "" {
			return nil, fmt.Errorf("PreToolUse %s: empty write path", toolName)
		}
		if !filepath.IsAbs(p) {
			if cwd == "" {
				return nil, fmt.Errorf("PreToolUse %s: relative path %q with no cwd in payload", toolName, p)
			}
			p = filepath.Join(cwd, p)
		}
		out = append(out, p)
	}
	return out, nil
}
