package guard

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"strings"
)

// AgyWriteTarget carries the path to check and whether agy needs it rewritten.
type AgyWriteTarget struct {
	Path        string
	WasRelative bool
}

// TargetFromAgyEvent resolves the native write target against the agent's
// declared cwd, not the hook process's configuration directory.
func TargetFromAgyEvent(payload []byte) (AgyWriteTarget, error) {
	var ev struct {
		Event    string `json:"hookEventName"`
		CWD      string `json:"cwd"`
		ToolCall struct {
			Name string                     `json:"name"`
			Args map[string]json.RawMessage `json:"args"`
		} `json:"toolCall"`
	}
	if err := json.Unmarshal(payload, &ev); err != nil {
		return AgyWriteTarget{}, fmt.Errorf("parse PreToolUse event: %w", err)
	}
	if ev.Event != "PreToolUse" {
		return AgyWriteTarget{}, fmt.Errorf("expected PreToolUse event")
	}
	switch ev.ToolCall.Name {
	case "write_file", "edit_file":
	default:
		return AgyWriteTarget{}, fmt.Errorf("unrecognized PreToolUse write tool %q", ev.ToolCall.Name)
	}
	if !filepath.IsAbs(ev.CWD) {
		return AgyWriteTarget{}, fmt.Errorf("PreToolUse must include an absolute workspace cwd")
	}
	if info, err := os.Stat(ev.CWD); err != nil || !info.IsDir() {
		return AgyWriteTarget{}, fmt.Errorf("PreToolUse workspace cwd %q is not an accessible directory", ev.CWD)
	}
	for key := range ev.ToolCall.Args {
		// Do not check one Path if another spelling could be decoded by the tool.
		if key != "Path" && strings.EqualFold(key, "Path") {
			return AgyWriteTarget{}, fmt.Errorf("PreToolUse %s: noncanonical args.Path field %q", ev.ToolCall.Name, key)
		}
	}
	var path string
	if err := json.Unmarshal(ev.ToolCall.Args["Path"], &path); err != nil || strings.TrimSpace(path) == "" || strings.ContainsRune(path, 0) {
		return AgyWriteTarget{}, fmt.Errorf("PreToolUse %s: expected a non-empty args.Path string", ev.ToolCall.Name)
	}
	relative := !filepath.IsAbs(path)
	// A Windows drive-relative or root-relative path isn't workspace-relative.
	if relative && (filepath.VolumeName(path) != "" || os.IsPathSeparator(path[0])) {
		return AgyWriteTarget{}, fmt.Errorf("PreToolUse %s: ambiguous write path %q", ev.ToolCall.Name, path)
	}
	targets, err := absTargets(ev.ToolCall.Name, ev.CWD, []string{path})
	if err != nil {
		return AgyWriteTarget{}, err
	}
	return AgyWriteTarget{Path: targets[0], WasRelative: relative}, nil
}
