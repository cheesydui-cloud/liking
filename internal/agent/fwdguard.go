package agent

import (
	"fmt"

	"liking/internal/fwdguard"
	"liking/internal/wsproto"
)

// validateForwardGuards re-checks the port-forward destinations the
// panel marked in this apply, on this machine, before anything
// lands. The panel validated them at save time; this second check
// is what stops a destination that bypassed the panel (hand-edited
// database, a config pushed by a compromised or stale panel) or a
// hostname that has since re-resolved to a blocked address.
//
// A nil ForwardGuards field means an old panel that never heard of
// guards: nothing to check. A non-nil list is checked in full —
// every forward re-validates loopback / link-local / unspecified /
// multicast, and strict (user-built) forwards additionally reject
// private and CGNAT addresses. Resolution failure fails closed:
// the apply is refused and the previous config keeps running.
func validateForwardGuards(cfg wsproto.ApplyConfig) error {
	if cfg.ForwardGuards == nil {
		return nil
	}
	for _, g := range cfg.ForwardGuards {
		level := fwdguard.LevelAdmin
		if g.Strict {
			level = fwdguard.LevelStrict
		}
		if err := fwdguard.ValidateHost(g.DestHost, level); err != nil {
			return fmt.Errorf("转发目标被拒绝: %w", err)
		}
	}
	return nil
}
