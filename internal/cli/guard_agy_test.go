package cli

import (
	"bytes"
	"encoding/json"
	"os"
	"path/filepath"
	"runtime"
	"slices"
	"strings"
	"testing"
	"testing/iotest"

	"github.com/kninetimmy/orch/internal/execx"
	"github.com/kninetimmy/orch/internal/state"
)

func agyPayload(t *testing.T, tool, cwd string, args any) string {
	t.Helper()
	b, err := json.Marshal(map[string]any{
		"hookEventName": "PreToolUse",
		"cwd":           cwd,
		"toolCall":      map[string]any{"name": tool, "args": args},
	})
	if err != nil {
		t.Fatal(err)
	}
	return string(b)
}

func requireAgyDecision(t *testing.T, env Env, wantDecision, wantReason string) agyHookOutput {
	t.Helper()
	stdout, stderr := &bytes.Buffer{}, &bytes.Buffer{}
	env.Stdout, env.Stderr = stdout, stderr
	if code := Run([]string{"guard", "agy"}, env); code != ExitOK || stderr.Len() != 0 {
		t.Fatalf("guard agy exit %d, stderr %q", code, stderr.String())
	}
	var out agyHookOutput
	if err := json.Unmarshal(stdout.Bytes(), &out); err != nil {
		t.Fatalf("invalid agy reply %q: %v", stdout.String(), err)
	}
	if out.Decision != wantDecision || !strings.Contains(out.Reason, wantReason) {
		t.Fatalf("reply %s, want %q with reason %q", stdout.String(), wantDecision, wantReason)
	}
	return out
}

func TestGuardAgyWorkspacePaths(t *testing.T) {
	env, _, _, root := guardRepo(t, 1)
	workspace := filepath.Join(root, "workspace")
	hookDir := filepath.Join(root, ".agents", "plugins", "orch-assist")
	for _, dir := range []string{workspace, hookDir} {
		if err := os.MkdirAll(dir, 0o755); err != nil {
			t.Fatal(err)
		}
	}
	t.Chdir(hookDir)
	env.RepoRoot = hookDir
	for _, tc := range []struct {
		tool, path, query, decision, reason, rewrite string
		exit                                         int
	}{
		{"write_file", "scratch.txt", "workspace/scratch.txt", "allow", "", filepath.Join(workspace, "scratch.txt"), 0},
		{"edit_file", "tracked.txt", "workspace/tracked.txt", "deny", "assist is read-only for repository files", "", 1},
		{"write_file", filepath.Join(workspace, "tracked space.txt"), "workspace/tracked space.txt", "deny", "assist is read-only for repository files", "", 1},
		{"edit_file", "unverifiable.txt", "workspace/unverifiable.txt", "deny", "cannot confirm ignore status", "", 128},
	} {
		t.Run(tc.query, func(t *testing.T) {
			probed := false
			env.Runner = fakeRunner{checkIgnoreExitFor: func(cmd execx.Cmd) int {
				probed = true
				if cmd.Name != "git" || !slices.Equal(cmd.Args, []string{"check-ignore", "-q", "--", tc.query}) {
					t.Fatalf("unexpected ignore probe: %+v", cmd)
				}
				return tc.exit
			}}
			env.Stdin = strings.NewReader(agyPayload(t, tc.tool, workspace, map[string]string{"Path": tc.path}))
			out := requireAgyDecision(t, env, tc.decision, tc.reason)
			if out.Overwrite["Path"] != tc.rewrite {
				t.Fatalf("Path rewrite = %q, want %q", out.Overwrite["Path"], tc.rewrite)
			}
			if !probed {
				t.Fatal("no ignore probe")
			}
		})
	}
}

func TestGuardAgyMalformedDenies(t *testing.T) {
	env, _, _, root := guardRepo(t, 0) // a mistaken check of any valid path would allow
	path := map[string]string{"Path": "scratch.txt"}
	for _, tc := range []struct{ name, input, reason string }{
		{"bad JSON", `{`, "parse PreToolUse event"},
		{"wrong event", `{"hookEventName":"PostToolUse"}`, "expected PreToolUse"},
		{"wrong tool", agyPayload(t, "read_file", root, path), "unrecognized PreToolUse write tool"},
		{"missing cwd", agyPayload(t, "write_file", "", map[string]string{"Path": filepath.Join(root, "scratch.txt")}), "absolute workspace cwd"},
		{"relative cwd", agyPayload(t, "edit_file", "relative", path), "absolute workspace cwd"},
		{"missing directory", agyPayload(t, "write_file", filepath.Join(root, "absent"), path), "not an accessible directory"},
		{"missing path", agyPayload(t, "write_file", root, map[string]string{"path": "scratch.txt"}), "args.Path"},
		{"ambiguous path", agyPayload(t, "write_file", root, map[string]string{"Path": "scratch.txt", "path": "tracked.txt"}), "args.Path"},
		{"wrong path type", agyPayload(t, "edit_file", root, map[string]int{"Path": 3}), "args.Path"},
		{"blank path", agyPayload(t, "edit_file", root, map[string]string{"Path": "  "}), "args.Path"},
	} {
		t.Run(tc.name, func(t *testing.T) {
			env.Stdin = strings.NewReader(tc.input)
			requireAgyDecision(t, env, "deny", tc.reason)
		})
	}
	if runtime.GOOS == "windows" {
		for _, path := range []string{`C:scratch.txt`, `\scratch.txt`} {
			env.Stdin = strings.NewReader(agyPayload(t, "write_file", root, map[string]string{"Path": path}))
			requireAgyDecision(t, env, "deny", "ambiguous write path")
		}
	}
	env.Stdin = iotest.ErrReader(os.ErrPermission)
	requireAgyDecision(t, env, "deny", "read PreToolUse event")
}

func TestGuardAgyOperationalErrorDenies(t *testing.T) {
	env, _, _, root := guardRepo(t, 0)
	if err := os.WriteFile(filepath.Join(root, filepath.FromSlash(state.Path)), []byte("{"), 0o600); err != nil {
		t.Fatal(err)
	}
	env.Stdin = strings.NewReader(agyPayload(t, "write_file", root, map[string]string{"Path": "scratch.txt"}))
	requireAgyDecision(t, env, "deny", "state.json")
}

func TestGuardAgyRefusesAnotherHostsDelivery(t *testing.T) {
	env, _, stderr, worktree := deliveryGuardEnv(t)
	target := filepath.Join(worktree, "x.txt")
	// Control: the guard's existing Delivery contract allows this registered branch.
	if code := Run([]string{"guard", "check", target}, env); code != ExitOK {
		t.Fatalf("guard check exit %d: %s", code, stderr)
	}
	for _, tc := range []struct{ cwd, path string }{
		{worktree, "x.txt"},
		{t.TempDir(), target},
	} {
		env.Stdin = strings.NewReader(agyPayload(t, "write_file", tc.cwd, map[string]string{"Path": tc.path}))
		requireAgyDecision(t, env, "deny", "this adapter supports Assist only")
	}
}
