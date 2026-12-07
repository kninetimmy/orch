package cli

import (
	"context"
	"encoding/json"
	"io"

	"github.com/kninetimmy/orch/internal/guard"
)

type agyHookOutput struct {
	Decision  string            `json:"decision"`
	Reason    string            `json:"reason,omitempty"`
	Overwrite map[string]string `json:"overwrite,omitempty"`
}

// guardAgy emits an explicit denial on a bad event or failed check. In agy
// "allow" delegates to the next hook or native permissions; "auto_approve"
// would change the approval policy.
func guardAgy(env Env, args []string) error {
	enc := json.NewEncoder(env.Stdout)
	deny := func(reason string) error {
		return enc.Encode(agyHookOutput{Decision: "deny", Reason: reason})
	}
	if len(args) != 0 {
		return deny("orch guard agy takes no arguments")
	}
	payload, err := io.ReadAll(env.Stdin)
	if err != nil {
		return deny("read PreToolUse event: " + err.Error())
	}
	target, err := guard.TargetFromAgyEvent(payload)
	if err != nil {
		return deny(err.Error())
	}
	v, err := guard.NewChecker(env.Runner).Check(context.Background(), guard.Request{
		Paths:      []string{target.Path},
		AssistOnly: true,
	})
	if err != nil {
		return deny(err.Error())
	}
	if !v.Allow {
		return deny(v.Reason)
	}
	out := agyHookOutput{Decision: "allow"}
	if target.WasRelative {
		// agy's native permission layer requires an absolute Path.
		out.Overwrite = map[string]string{"Path": target.Path}
	}
	return enc.Encode(out)
}
