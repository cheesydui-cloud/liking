package geoip

import "testing"

func TestLookupHits(t *testing.T) {
	cases := map[string]string{
		"8.8.8.8":         "US", // Google DNS
		"1.1.1.1":         "AU", // Cloudflare/APNIC anycast block
		"223.5.5.5":       "CN", // AliDNS
		"114.114.114.114": "CN",
		"139.162.0.1":     "SG", // Linode Singapore block
		"47.74.0.1":       "JP", // Alibaba block allocated to JP
		"168.126.63.1":    "KR", // KT
		"77.88.8.8":       "RU", // Yandex DNS
	}
	for ip, want := range cases {
		if got := Lookup(ip); got != want {
			t.Errorf("Lookup(%s) = %q, want %q", ip, got, want)
		}
	}
}

func TestLookupMisses(t *testing.T) {
	for _, ip := range []string{
		"", "not-an-ip", "999.1.1.1", "example.com",
		"10.0.0.1", "192.168.1.1", "172.16.0.5", "127.0.0.1",
		"224.0.0.1", "0.0.0.0", "255.255.255.255",
		"::1", "2001:4860:4860::8888", // IPv6 is not covered by design
	} {
		if got := Lookup(ip); got != "" {
			t.Errorf("Lookup(%q) = %q, want empty", ip, got)
		}
	}
}

func TestValidCountryCode(t *testing.T) {
	for _, c := range []string{"JP", "jp", " us ", "CN", "HK", "TW"} {
		if !ValidCountryCode(c) {
			t.Errorf("ValidCountryCode(%q) = false, want true", c)
		}
	}
	for _, c := range []string{"", "XX", "USA", "J", "12", "J P"} {
		if ValidCountryCode(c) {
			t.Errorf("ValidCountryCode(%q) = true, want false", c)
		}
	}
	if got := Normalize(" jp "); got != "JP" {
		t.Errorf("Normalize = %q, want JP", got)
	}
}
