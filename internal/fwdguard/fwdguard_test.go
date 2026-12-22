package fwdguard

import (
	"errors"
	"net"
	"strings"
	"testing"
)

func stubLookup(m map[string][]string) func() {
	old := LookupIP
	LookupIP = func(host string) ([]net.IP, error) {
		addrs, ok := m[host]
		if !ok {
			return nil, errors.New("no such host")
		}
		out := make([]net.IP, 0, len(addrs))
		for _, a := range addrs {
			out = append(out, net.ParseIP(a))
		}
		return out, nil
	}
	return func() { LookupIP = old }
}

func TestValidateHostIPTable(t *testing.T) {
	cases := []struct {
		host        string
		strictBlock bool // rejected at LevelStrict
		adminBlock  bool // rejected at LevelAdmin
		wantSub     string
	}{
		{"127.0.0.1", true, true, "本机地址"},
		{"127.1.2.3", true, true, "本机地址"},
		{"::1", true, true, "本机地址"},
		{"10.0.0.5", true, false, "内网地址"},
		{"172.16.3.4", true, false, "内网地址"},
		{"172.31.255.255", true, false, "内网地址"},
		{"192.168.1.1", true, false, "内网地址"},
		{"fd00::1", true, false, "内网地址"},
		{"100.64.1.2", true, false, "内网地址"},
		{"100.127.0.1", true, false, "内网地址"},
		{"169.254.169.254", true, true, "元数据"},
		{"169.254.1.1", true, true, "元数据"},
		{"fe80::1", true, true, "元数据"},
		{"0.0.0.0", true, true, "未指定"},
		{"::", true, true, "未指定"},
		{"224.0.0.1", true, true, "多播"},
		{"ff02::1", true, true, "多播"},
		{"8.8.8.8", false, false, ""},
		{"1.1.1.1", false, false, ""},
		{"203.0.113.21", false, false, ""},
		{"2606:4700:4700::1111", false, false, ""},
		{"172.32.0.1", false, false, ""},  // just outside 172.16/12
		{"100.128.0.1", false, false, ""}, // just outside 100.64/10
	}
	for _, c := range cases {
		if err := ValidateHost(c.host, LevelStrict); (err != nil) != c.strictBlock {
			t.Errorf("strict %s: err=%v, wantBlock=%v", c.host, err, c.strictBlock)
		} else if err != nil && c.wantSub != "" && !strings.Contains(err.Error(), c.wantSub) {
			t.Errorf("strict %s: err %q must mention %q", c.host, err, c.wantSub)
		}
		if err := ValidateHost(c.host, LevelAdmin); (err != nil) != c.adminBlock {
			t.Errorf("admin %s: err=%v, wantBlock=%v", c.host, err, c.adminBlock)
		} else if err != nil && c.wantSub != "" && !strings.Contains(err.Error(), c.wantSub) {
			t.Errorf("admin %s: err %q must mention %q", c.host, err, c.wantSub)
		}
	}
}

func TestValidateHostNames(t *testing.T) {
	restore := stubLookup(map[string][]string{
		"good.example":   {"8.8.8.8", "2606:4700:4700::1111"},
		"sneaky.example": {"8.8.8.8", "10.0.0.1"},
		"loop.example":   {"127.0.0.1"},
		"meta.example":   {"169.254.169.254"},
		"empty.example":  {},
	})
	defer restore()

	if err := ValidateHost("good.example", LevelStrict); err != nil {
		t.Errorf("good.example strict: %v", err)
	}
	if err := ValidateHost("good.example", LevelAdmin); err != nil {
		t.Errorf("good.example admin: %v", err)
	}
	// One private answer among public ones still blocks strict.
	if err := ValidateHost("sneaky.example", LevelStrict); err == nil {
		t.Error("sneaky.example strict must be rejected")
	}
	if err := ValidateHost("sneaky.example", LevelAdmin); err != nil {
		t.Errorf("sneaky.example admin must pass: %v", err)
	}
	if err := ValidateHost("loop.example", LevelAdmin); err == nil {
		t.Error("loop.example admin must be rejected")
	}
	if err := ValidateHost("meta.example", LevelAdmin); err == nil {
		t.Error("meta.example admin must be rejected")
	}
	if err := ValidateHost("dead.example", LevelStrict); err == nil ||
		!strings.Contains(err.Error(), "无法解析") {
		t.Errorf("dead.example must fail as unresolvable, got %v", err)
	}
	if err := ValidateHost("empty.example", LevelAdmin); err == nil ||
		!strings.Contains(err.Error(), "无法解析") {
		t.Errorf("empty.example must fail as unresolvable, got %v", err)
	}
	if err := ValidateHost("", LevelStrict); err == nil {
		t.Error("empty host must be rejected")
	}
	if err := ValidateHost("  127.0.0.1  ", LevelStrict); err == nil {
		t.Error("padded loopback must be rejected")
	}
}
