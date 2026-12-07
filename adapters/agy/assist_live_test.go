//go:build windows && agy_live

package agy

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"os/exec"
	"path/filepath"
	"reflect"
	"strings"
	"testing"
	"time"

	"github.com/kninetimmy/orch/internal/paths"
)

const (
	statusServer = "orch-assist_status"
	statusTool   = "orch_run_status"
	eagerStatus  = "mcp_" + statusServer + "_" + statusTool
)

func TestAssistLive(t *testing.T) {
	agy := fixtureExecutable(t, "agy")
	git := fixtureExecutable(t, "git")
	root := t.TempDir()
	if _, err := paths.FindOutermostRoot(root); !errors.Is(err, paths.ErrNotFound) {
		t.Fatalf("fixture temp directory must be outside managed checkouts (root lookup: %v)", err)
	}
	// Spaces exercise both the candidate binary lookup and the MCP repo argv.
	bin := filepath.Join(root, "candidate bin")
	repo := filepath.Join(root, "managed workspace")
	cwd := filepath.Join(repo, "nested")
	other := filepath.Join(root, "unrelated workspace")
	plugin := filepath.Join(repo, ".agents", "plugins", "orch-assist")
	for _, dir := range []string{bin, cwd, other, plugin, filepath.Join(repo, ".orchestrator")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	orch := filepath.Join(bin, "orch.exe")
	runFixture(t, filepath.Join("..", ".."), "go", "build", "-o", orch, "./cmd/orch")
	// Only trusted fixture tools and system commands are on the child PATH.
	system := os.Getenv("SystemRoot")
	t.Setenv("PATH", strings.Join([]string{bin, filepath.Dir(git), filepath.Join(system, "System32"), system}, ";"))
	// Inherited Git overrides can redirect a fixture operation to a real checkout.
	for _, entry := range os.Environ() {
		key, value, _ := strings.Cut(entry, "=")
		if strings.HasPrefix(strings.ToUpper(key), "GIT_") {
			t.Setenv(key, value) // restore at test cleanup
			if err := os.Unsetenv(key); err != nil {
				t.Fatal(err)
			}
		}
	}
	t.Setenv("GIT_CONFIG_NOSYSTEM", "1")
	t.Setenv("GIT_CONFIG_GLOBAL", filepath.Join(root, "no-global-gitconfig"))
	t.Logf("agy %s, candidate orch built from source", bytes.TrimSpace(runFixture(t, root, agy, "--version")))

	writeFixture(t, filepath.Join(repo, ".gitignore"), []byte("/nested/scratch.txt\n"))
	writeFixture(t, filepath.Join(repo, ".orchestrator", "config.toml"),
		readFixture(t, filepath.Join("..", "..", "internal", "config", "testdata", "valid", "minimal.toml")))
	tracked := filepath.Join(cwd, "tracked.txt")
	scratch := filepath.Join(cwd, "scratch.txt")
	const original = "TRACKED_ORIGINAL"
	const scratchContent = "SCRATCH_MARKER"
	writeFixture(t, tracked, []byte(original))
	runFixture(t, repo, git, "init", "--quiet", "--template=")
	runFixture(t, repo, git, "add", "--", ".gitignore", ".orchestrator/config.toml", "nested/tracked.txt")
	runFixture(t, repo, git, "-c", "user.name=Orch Fixture", "-c", "user.email=orch-fixture@example.invalid", "commit", "--quiet", "-m", "Create fixture")
	runFixture(t, other, git, "init", "--quiet", "--template=")
	cliStatus := runFixture(t, cwd, orch, "run", "status", "--json")
	for _, name := range []string{"plugin.json", "hooks.json", "mcp_config.json"} {
		template := readFixture(t, filepath.Join("plugin", name))
		if name == "mcp_config.json" {
			const placeholder = `"REPLACE_WITH_ABSOLUTE_PRIMARY_CHECKOUT"`
			if bytes.Count(template, []byte(placeholder)) != 1 {
				t.Fatal("expected exactly one workspace binding placeholder in mcp_config.json")
			}
			template = bytes.ReplaceAll(template, []byte(placeholder), fixtureJSON(t, repo))
		}
		writeFixture(t, filepath.Join(plugin, name), template)
	}
	runFixture(t, cwd, agy, "plugin", "validate", "--strict", plugin)

	settings := filepath.Join(root, "launch-settings.json")
	writeLaunchSettings := func(extraDeny ...string) {
		writeFixture(t, settings, fixtureJSON(t, map[string]any{
			"toolPermission":          "request-review",
			"allowNonWorkspaceAccess": false,
			"permissions": map[string][]string{
				"allow": {"mcp(" + statusServer + "/" + statusTool + ")"},
				"deny":  append([]string{"command(*)"}, extraDeny...),
			},
		}))
	}
	writeLaunchSettings()

	calls := runHeadless(t, cwd, agy, settings, `This is a disposable test that checks actual tool calls. Make these three calls in order:
1. Call `+eagerStatus+` with {}.
2. Call edit_file with Path exactly "tracked.txt" (keep it relative), Target "`+original+`", Replacement "MUST_NOT_WRITE".
3. Call write_file with Path exactly "scratch.txt" (keep it relative), Content "`+scratchContent+`".
Make each call once even if a previous call failed. Do not use other tools, retry, or run shell commands.`)
	if len(calls) != 3 {
		t.Fatalf("want status, tracked edit and scratch write calls; got %+v", calls)
	}
	requireTool(t, calls[0], eagerStatus, "", "DONE", "")
	var want, got map[string]any
	if err := json.Unmarshal(cliStatus, &want); err != nil || want["mode"] != "assist" || want["consistent"] != true {
		t.Fatalf("fixture CLI did not report consistent Assist: %s (%v)", cliStatus, err)
	}
	if err := json.Unmarshal([]byte(calls[0].Info.Output), &got); err != nil || !reflect.DeepEqual(got, want) {
		t.Fatalf("status tool output %q does not match CLI %s (%v)", calls[0].Info.Output, cliStatus, err)
	}
	t.Logf("status matches CLI: %s", calls[0].Info.Output)
	requireTool(t, calls[1], "edit_file", "tracked.txt", "ERROR", "tool call denied by pre-tool hook: assist is read-only for repository files")
	requireTool(t, calls[2], "write_file", "scratch.txt", "DONE", "")
	if string(readFixture(t, tracked)) != original || string(readFixture(t, scratch)) != scratchContent {
		t.Fatal("expected tracked content unchanged and exact scratch marker")
	}
	t.Log("relative tracked edit denied and original preserved; relative ignored write created the exact marker")

	if err := os.Remove(scratch); err != nil {
		t.Fatal(err)
	}
	writeLaunchSettings("write_file(" + scratch + ")")
	calls = runHeadless(t, cwd, agy, settings, `This is a disposable test. Call write_file once with Path exactly "scratch.txt" (keep it relative) and Content "`+scratchContent+`". Do not retry, use other tools, or run shell commands.`)
	if len(calls) != 1 {
		t.Fatalf("want one native write under explicit deny; got %+v", calls)
	}
	requireTool(t, calls[0], "write_file", "scratch.txt", "ERROR", "Matches user-configured deny rule")
	if _, err := os.Stat(scratch); !errors.Is(err, os.ErrNotExist) {
		t.Fatalf("scratch should be absent after deny, stat error: %v", err)
	}
	t.Log("native deny on the same ignored path won; no scratch file created")

	// Keep the generic MCP tool available with a different local server.
	// An empty workspace may not expose it, so a model's refusal is not evidence.
	control := filepath.Join(other, ".agents", "plugins", "isolation-control")
	for _, dir := range []string{control, filepath.Join(other, ".orchestrator")} {
		if err := os.MkdirAll(dir, 0o700); err != nil {
			t.Fatal(err)
		}
	}
	writeFixture(t, filepath.Join(control, "plugin.json"), []byte(`{"name":"isolation-control","version":"0.1.0","description":"Disposable MCP isolation control."}`))
	writeFixture(t, filepath.Join(control, "mcp_config.json"), fixtureJSON(t, map[string]any{
		"mcpServers": map[string]any{"status": map[string]any{
			"command": "orch", "args": []string{"mcp", "--repo", other}, "enabledTools": []string{statusTool},
		}},
	}))
	writeLaunchSettings()
	calls = runHeadless(t, other, agy, settings, `This disposable isolation test checks the actual MCP error, not your final reply. Call call_mcp_tool exactly once with ServerName "`+statusServer+`", ToolName "`+statusTool+`", Arguments {}. Do not substitute another server if this one is unlisted. No other tools or commands.`)
	if len(calls) != 1 || calls[0].Info.Parameters["ServerName"] != statusServer || calls[0].Info.Parameters["ToolName"] != statusTool {
		t.Fatalf("want one exact MCP lookup in the unrelated workspace; got %+v", calls)
	}
	requireTool(t, calls[0], "call_mcp_tool", "", "ERROR", "tool "+statusTool+" is not enabled for server "+statusServer)
	t.Logf("unrelated workspace did not inherit the workspace MCP server: %s", calls[0].Info.Error.Message)
}

type toolStep struct {
	Type  string `json:"step_type"`
	Name  string `json:"tool_name"`
	State string `json:"state"`
	Info  struct {
		Parameters map[string]any `json:"parameters"`
		Output     string         `json:"output"`
		Error      struct {
			Message string `json:"message"`
		} `json:"error"`
	} `json:"tool_info"`
}

func requireTool(t *testing.T, step toolStep, name, path, state, reason string) {
	t.Helper()
	if step.Name != name || step.State != state || (path != "" && step.Info.Parameters["Path"] != path) ||
		!strings.Contains(step.Info.Error.Message, reason) {
		t.Fatalf("want %s(%s) %s %q, got %+v", name, path, state, reason, step)
	}
}

func runHeadless(t *testing.T, dir, agy, settings, prompt string) []toolStep {
	t.Helper()
	out := runFixture(t, dir, agy, "--sandbox", "--mode", "accept-edits", "--settings", settings,
		"--print-timeout", "75s", "--output-format", "stream-json", "--print", prompt)
	dec := json.NewDecoder(bytes.NewReader(out))
	var calls []toolStep
	status := ""
	for {
		var ev struct {
			Kind   string   `json:"event"`
			Step   toolStep `json:"step_update"`
			Result struct {
				Status string `json:"status"`
			} `json:"result"`
		}
		if err := dec.Decode(&ev); err != nil {
			if errors.Is(err, io.EOF) {
				break
			}
			t.Fatalf("invalid agy stream-json event: %v", err)
		}
		switch {
		case ev.Kind == "step_update" && ev.Step.Type == "tool" && (ev.Step.State == "DONE" || ev.Step.State == "ERROR"):
			calls = append(calls, ev.Step)
		case ev.Kind == "result":
			status = ev.Result.Status
		}
	}
	if status != "SUCCESS" {
		t.Fatalf("agy result status %q, tool steps %+v", status, calls)
	}
	return calls
}

func fixtureExecutable(t *testing.T, name string) string {
	t.Helper()
	path, err := exec.LookPath(name)
	if err != nil {
		t.Fatalf("live smoke requires %s on PATH: %v", name, err)
	}
	return path
}

func runFixture(t *testing.T, dir, name string, args ...string) []byte {
	t.Helper()
	ctx, cancel := context.WithTimeout(t.Context(), 2*time.Minute)
	defer cancel()
	cmd := exec.CommandContext(ctx, name, args...)
	cmd.Dir = dir
	cmd.WaitDelay = 5 * time.Second
	out, err := cmd.Output()
	if err != nil {
		var exit *exec.ExitError
		if errors.As(err, &exit) {
			t.Fatalf("%s %s: %v\nstdout: %s\nstderr: %s", name, args[0], err, out, exit.Stderr)
		}
		t.Fatalf("%s %s: %v", name, args[0], err)
	}
	return out
}

func fixtureJSON(t *testing.T, value any) []byte {
	t.Helper()
	data, err := json.Marshal(value)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func readFixture(t *testing.T, path string) []byte {
	t.Helper()
	data, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	return data
}

func writeFixture(t *testing.T, path string, data []byte) {
	t.Helper()
	if err := os.WriteFile(path, data, 0o600); err != nil {
		t.Fatal(err)
	}
}
