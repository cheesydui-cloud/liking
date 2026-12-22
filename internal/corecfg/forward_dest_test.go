package corecfg

import (
	"fmt"
	"strings"
	"testing"

	"liking/internal/db"
	"liking/internal/wsproto"
)

func pfInbound(owner int64, destHost string) *db.Inbound {
	return &db.Inbound{
		Profile:     ProfilePortForward,
		Port:        30000,
		OwnerUserID: owner,
		Settings:    fmt.Sprintf(`{"dest_host":%q,"dest_port":443,"network":"tcp"}`, destHost),
	}
}

// The panel-side gate: Normalize must refuse a user-built forward
// to the entry machine itself or its LAN, refuse loopback/metadata
// for admin-built ones too, and let an admin private target pass.
func TestNormalizePortForwardDestLevels(t *testing.T) {
	cases := []struct {
		name    string
		owner   int64
		host    string
		wantErr string // substring; "" means allowed
	}{
		{"user loopback", 7, "127.0.0.1", "本机地址"},
		{"user metadata", 7, "169.254.169.254", "元数据"},
		{"user private", 7, "192.168.1.1", "内网地址"},
		{"user cgnat", 7, "100.64.0.9", "内网地址"},
		{"user public", 7, "8.8.8.8", ""},
		{"admin loopback", 0, "127.0.0.1", "本机地址"},
		{"admin metadata", 0, "169.254.169.254", "元数据"},
		{"admin unspecified", 0, "0.0.0.0", "未指定"},
		{"admin private allowed", 0, "192.168.1.1", ""},
		{"admin cgnat allowed", 0, "100.64.0.9", ""},
		{"admin public", 0, "8.8.8.8", ""},
	}
	for _, c := range cases {
		err := Normalize(pfInbound(c.owner, c.host), nil)
		if c.wantErr == "" {
			if err != nil {
				t.Errorf("%s: must pass, got %v", c.name, err)
			}
			continue
		}
		if err == nil || !strings.Contains(err.Error(), c.wantErr) {
			t.Errorf("%s: must fail mentioning %q, got %v", c.name, c.wantErr, err)
		}
	}
}

// Guards must mirror what the xray build would actually render: a
// user-built forward without an enabled owner client never lands,
// so it must not block the whole apply either.
func TestCollectForwardGuardsMirrorsRender(t *testing.T) {
	admin := pfInbound(0, "192.168.1.1")
	admin.ID, admin.Enabled, admin.Core = 1, true, CoreXray

	userOK := pfInbound(7, "8.8.8.8")
	userOK.ID, userOK.Enabled, userOK.Core = 2, true, CoreXray

	userOrphan := pfInbound(8, "127.0.0.1") // no owner client: not rendered
	userOrphan.ID, userOrphan.Enabled, userOrphan.Core = 3, true, CoreXray

	disabled := pfInbound(0, "127.0.0.1")
	disabled.ID, disabled.Enabled, disabled.Core = 4, false, CoreXray

	other := &db.Inbound{ID: 5, Profile: ProfileVLESSReality, Enabled: true, Core: CoreXray}

	clients := map[int64][]*db.Client{
		2: {{UserID: 7, Enabled: true, Email: "u7@liking"}},
	}
	guards := collectForwardGuards([]*db.Inbound{admin, userOK, userOrphan, disabled, other}, clients)
	want := []wsproto.ForwardGuard{
		{DestHost: "192.168.1.1", Strict: false},
		{DestHost: "8.8.8.8", Strict: true},
	}
	if len(guards) != len(want) {
		t.Fatalf("guards = %+v, want %+v", guards, want)
	}
	for i := range want {
		if guards[i] != want[i] {
			t.Fatalf("guards[%d] = %+v, want %+v", i, guards[i], want[i])
		}
	}
	// Never nil: an empty result is a positive statement.
	if got := collectForwardGuards(nil, nil); got == nil || len(got) != 0 {
		t.Fatalf("empty guards must be non-nil empty, got %#v", got)
	}
}
