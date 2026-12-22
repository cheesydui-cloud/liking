package corecfg

import (
	"strings"

	"liking/internal/db"
	"liking/internal/fwdguard"
	"liking/internal/wsproto"
)

// ValidateForwardDest checks a port-forward destination against the
// shared fwdguard rules. The strictness follows the inbound's
// owner: a forward a user built for themselves (OwnerUserID != 0)
// may only point at public addresses — never at the entry machine
// itself, its LAN, or a cloud metadata address. An admin-built
// forward (OwnerUserID == 0) may land on a private address, but
// loopback / link-local / metadata stay banned for everyone.
//
// OwnerUserID is reliable at Normalize time: the user path sets it
// in forwardFromReq (create) or carries it from the stored row
// (update) before prepareInbound runs, and the admin path leaves
// it 0.
func ValidateForwardDest(host string, ownerUserID int64) error {
	level := fwdguard.LevelAdmin
	if ownerUserID != 0 {
		level = fwdguard.LevelStrict
	}
	return fwdguard.ValidateHost(host, level)
}

// collectForwardGuards lists the port-forward destinations the
// agent must re-validate at apply time. It mirrors the xray build's
// own inclusion rules for port-forward inbounds (enabled, xray
// core, and — for user-built ones — an enabled owner client), so a
// forward that would not actually render never blocks the whole
// config push. The returned slice is never nil: an empty list is a
// positive "no guards" statement to the agent.
func collectForwardGuards(ins []*db.Inbound, clients map[int64][]*db.Client) []wsproto.ForwardGuard {
	guards := []wsproto.ForwardGuard{}
	for _, in := range ins {
		if in == nil || !in.Enabled || in.Profile != ProfilePortForward || in.Core != CoreXray {
			continue
		}
		if in.OwnerUserID != 0 {
			if _, _, ok := ownerPortClient(in, clients[in.ID]); !ok {
				continue
			}
		}
		host := strings.TrimSpace(ParseSettings(in.Settings).String("dest_host"))
		if host == "" {
			continue
		}
		guards = append(guards, wsproto.ForwardGuard{
			DestHost: host,
			Strict:   in.OwnerUserID != 0,
		})
	}
	return guards
}
