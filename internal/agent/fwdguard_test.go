package agent

import (
	"encoding/json"
	"strings"
	"testing"

	"liking/internal/wsproto"
)

// Drill: a config written by hand, bypassing the panel entirely
// (no Normalize ever ran on it), that points a user-built forward
// at the entry machine itself must be refused by the agent before
// anything lands.
func TestValidateForwardGuardsHandwrittenConfig(t *testing.T) {
	handwritten := []byte(`{
		"rev": "deadbeef",
		"forward_guards": [
			{"dest_host": "127.0.0.1", "strict": true}
		]
	}`)
	var cfg wsproto.ApplyConfig
	if err := json.Unmarshal(handwritten, &cfg); err != nil {
		t.Fatal(err)
	}
	err := validateForwardGuards(cfg)
	if err == nil {
		t.Fatal("strict guard to 127.0.0.1 must be refused")
	}
	if !strings.Contains(err.Error(), "本机地址") {
		t.Fatalf("refusal must say why: %v", err)
	}
}

func TestValidateForwardGuardsLevels(t *testing.T) {
	mk := func(guards ...wsproto.ForwardGuard) wsproto.ApplyConfig {
		return wsproto.ApplyConfig{ForwardGuards: guards}
	}
	// Loopback is banned for every forward, admin-built included.
	if err := validateForwardGuards(mk(wsproto.ForwardGuard{DestHost: "127.0.0.1"})); err == nil {
		t.Error("admin guard to 127.0.0.1 must be refused")
	}
	// Cloud metadata is banned for everyone.
	if err := validateForwardGuards(mk(wsproto.ForwardGuard{DestHost: "169.254.169.254"})); err == nil {
		t.Error("admin guard to metadata must be refused")
	}
	// Private is fine for an admin-built forward…
	if err := validateForwardGuards(mk(wsproto.ForwardGuard{DestHost: "192.168.1.10"})); err != nil {
		t.Errorf("admin guard to private must pass: %v", err)
	}
	// …but not for a user-built (strict) one.
	if err := validateForwardGuards(mk(wsproto.ForwardGuard{DestHost: "192.168.1.10", Strict: true})); err == nil {
		t.Error("strict guard to private must be refused")
	}
	// Public passes at both levels.
	if err := validateForwardGuards(mk(
		wsproto.ForwardGuard{DestHost: "8.8.8.8"},
		wsproto.ForwardGuard{DestHost: "1.1.1.1", Strict: true},
	)); err != nil {
		t.Errorf("public guards must pass: %v", err)
	}
	// An empty (but present) list is a clean pass.
	if err := validateForwardGuards(mk()); err != nil {
		t.Errorf("empty guard list must pass: %v", err)
	}
	// A missing field (old panel) is not an error either.
	if err := validateForwardGuards(wsproto.ApplyConfig{}); err != nil {
		t.Errorf("nil guards must pass: %v", err)
	}
}
