# Antigravity CLI: Assist only

This source adapter lets local Antigravity CLI (`agy`) inspect Orch run
status and apply the Orch Assist policy to native file writes. It is not a
Delivery host. The tested client is Windows `agy` **1.5.25**.

## Enable in one workspace

1. Use a repository already managed by Orch. From this Orch source checkout,
   build the matching engine with `go build -o <trusted-bin>/orch.exe ./cmd/orch`.
   Put that directory first on `PATH` **for the shell that launches agy** and
   verify `Get-Command orch` points to that binary. Both adapter components
   resolve `orch` using that environment; an older engine without `guard agy`
   is not enough.
2. In the managed repository's primary checkout, copy the three files from
   [`plugin/`](plugin/) into `.agents/plugins/orch-assist/`. In that local
   `mcp_config.json`, replace `REPLACE_WITH_ABSOLUTE_PRIMARY_CHECKOUT` with the
   absolute path of that checkout as a JSON string (for example,
   `"C:/work/my-project"`). Leave `enabledTools` set to just `orch_run_status`.
   Keep this machine-specific registration local. Do not put the engine in
   writable scratch. If you ignore the plugin files in Git, protect them with
   native path-specific agy denies; Orch allows ordinary ignored paths.
3. In the checkout, run `agy plugin validate --strict .agents/plugins/orch-assist`
   and start local `agy` from the same shell. Check `/hooks` for the plugin's
   active `orch-assist` hook. Ask agy to call `orch_run_status` from
   `orch-assist_status` with `{}`. Approve just that tool if asked. Compare the
   tool's returned JSON, not the model's summary, to `orch run status --json`
   in that checkout.

For a one-shot headless status request from PowerShell:

```powershell
agy --settings '{"permissions":{"allow":["mcp(orch-assist_status/orch_run_status)"]}}' --output-format stream-json --print 'Call mcp_orch-assist_status_orch_run_status with {}.'
```

This is a launch-only permission, not a global settings edit. Do not install
the pinned plugin globally or grant all MCP tools. The status server is bound
by `--repo` when it starts; it does not use a tool input or change repository
when the session changes directory. Open a separate workspace without this
plugin to leave that binding behind. `enabledTools` is an agy exposure filter,
not a change to the underlying [`orch mcp`](../../docs/mcp-status.md) server
or its authorization.

## Native writes and limitations

- The workspace `PreToolUse` matcher covers **both** `write_file` and
  `edit_file`, and **only** those names. The hook checks `toolCall.args.Path`
  against the event `cwd`, not the hook process's config directory. An
  allowed relative path is passed to agy as an absolute `Path`, which agy
  1.5.25 requires at its native permission check.
- The shared engine still refuses tracked and other non-ignored repository
  files in Assist and allows ordinary Git-ignored scratch. When Orch has no
  objection, the hook delegates to agy's normal permission checks rather
  than auto-approving or overriding them. A native deny still wins, including
  on an ignored path that Orch would allow.
- A running hook explicitly denies malformed events and checks it cannot
  complete. It also denies writes to managed targets in Delivery, including
  writes inside a registered worktree for a different host. The status tool
  can still report a Delivery run; inspection is not write authority.
- **If the hook doesn't run, Orch fails open for these tools.** A missing,
  disabled or misconfigured plugin or an engine that cannot launch can leave
  only native agy permissions in effect. A successful status call or config
  validation alone does not prove the write hook runs. Confirm a denial in
  a disposable repository before relying on it. The hook isn't a sandbox:
  it does not cover the terminal, other tools, or actions outside agy.
- In earlier disposable Windows probes, sandboxed agy `run_command` failed
  even for `echo`; `git` and `orch` reported DLL initialization failure
  (`0xC0000142`). The hook, MCP subprocess and native file tools worked
  independently of that terminal. This adapter does not fix the sandbox or
  require disabling it.

## Repeatable Windows smoke

From the candidate Orch source checkout, with Go 1.26+, Git and a signed-in
`agy` on `PATH`, run:

```powershell
go test -tags=agy_live -count=1 -v -run '^TestAssistLive$' ./adapters/agy
```

This opt-in test is not run by CI. Use a profile without unrelated active
hooks, plugins or MCP servers. The test builds and launches the candidate
engine from a temporary directory, installs only workspace fixture configs,
and asks agy to make exact calls. The prompts and repository files are
disposable, but agy still uses its normal signed-in model and session storage.
The test makes no global settings changes and uses no agy terminal calls.

It compares the actual streamed MCP tool output to CLI status, verifies a
relative tracked edit returns Orch's denial and preserves the file, verifies
a relative ignored write creates the exact marker, then verifies an exact
launch-only native deny prevents creation at that same path. A second
workspace with its own disposable MCP server attempts the first workspace's
status call and must get a real tool error, not just say it is unavailable.
The test fails if the model does not make the expected calls. The ordinary Go
suite separately covers malformed events, failed checks and Delivery refusal
with an existing guard allowance as the control.

## What changes, and what stays the same

| Element | Before and after |
| --- | --- |
| `plugin.json`, `hooks.json`, `mcp_config.json` | Before #575 there was no agy adapter. After #575 these are opt-in, workspace-local templates for discovery, two native write tools and one status tool. They do not install or modify any other plugin or global configuration. |
| `runGuard` and `guardUsage`; new `guardAgy` and `agyHookOutput` | The router adds `guard agy`, which takes no flags and returns agy's deny or delegating allow JSON. `guard check` still uses argv and exit status; `guard claude` and `guard codex` still use their existing deny JSON, silent allow and blocking-error exit. OpenCode still calls `guard check`. |
| `TargetFromAgyEvent`, `AgyWriteTarget` and shared `absTargets` | The new decoder validates the agy event and its workspace/path; the common relative-path resolution and both older event decoders' behavior are unchanged. Only the agy reply can normalize an allowed relative `Path` for native permissions. |
| `guard.Request.AssistOnly` and `evaluate` | Only `guard agy` sets the new narrowing flag. It applies to **every** managed Delivery target checked by that verb, not just one write tool or one other host's worktree. Requests without the flag follow the prior rules in both modes. `Checker.Check`, root/path discovery, ignore checks and state/lock checks are unchanged. |
| `orch_run_status`, `orch mcp --repo` and `orch run status --json` | Unchanged in the engine, including their status document and bindings. This workspace template exposes only `orch_run_status` in agy. No existing MCP tool or resource changes and no lifecycle endpoint is added or enabled by this adapter. |
| `TestAssistLive` and the guard regression tests | New fixture coverage; the existing host guard parity tests and ordinary CI commands still run as before. The root README lists this adapter separately from the three Delivery hosts. |
| Delivery host selection, setup and lifecycle | Unchanged: Claude Code, Codex CLI and OpenCode V2 remain the selectable hosts. No agy roles, lifecycle integration, install/upgrade automation or configuration migrations. |

## Remaining host milestones

1. Native command execution, then setup and diagnostics (`doctor`).
2. Exact model and reasoning-effort routing for each role.
3. Full human-gated Delivery: plans, dispatch, review, CI and merge.
4. Recovery, wider OS support, install/upgrade and optional host features.
