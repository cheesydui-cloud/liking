// Package geoip resolves a public IPv4 address to an ISO 3166-1 alpha-2
// country code, fully offline. It never calls a network API.
//
// Data: DB-IP free country database (CC BY 4.0, https://db-ip.com),
// redistributed by github.com/sapics/ip-location-db, snapshot 2026-12-13.
// Regenerate with scripts/gen-geoip.py.
//
// Coverage trade-off: the embedded table is the complete IPv4 country
// table (366,769 ranges), stored as a partition of [0, 2^32) — each
// 5-byte record is (start uint32 BE, country index uint8) and runs until
// the next record's start; index 0 means unknown (private, reserved or
// unallocated space). Gzip-compressed it is ~1.1 MB in the binary and
// ~1.8 MB in memory. IPv6 is deliberately not covered: the IPv6 country
// table is several times larger, instance addresses are IPv4 in
// practice, and an IPv6 lookup simply returns "" (unknown).
package geoip

import (
	"bytes"
	"compress/gzip"
	_ "embed"
	"encoding/base64"
	"encoding/binary"
	"io"
	"net"
	"sort"
	"strings"
	"sync"
)

// The table ships as base64 text (country_ipv4.b64) so the repository only
// carries UTF-8 files; it decodes to the gzip stream gen-geoip.py produces.
// (v0.11.0 #20 evaluated storing the raw gzip instead — worth ~0.37MB of
// binary — but the release channel syncs UTF-8 text only, the same reason
// the font shards travel as .b64, so the base64 form stays.)

//go:embed country_ipv4.b64
var compressedB64 string

// countries is the sorted country list; record index i (1-based) means
// countries[i-1]. Index 0 is unknown. Keep in sync with gen-geoip.py.
var countries = []string{
	"AD", "AE", "AF", "AG", "AI", "AL", "AM", "AO", "AQ", "AR", "AS", "AT", "AU", "AW", "AX", "AZ",
	"BA", "BB", "BD", "BE", "BF", "BG", "BH", "BI", "BJ", "BL", "BM", "BN", "BO", "BQ", "BR", "BS", "BT", "BV", "BW", "BY", "BZ",
	"CA", "CC", "CD", "CF", "CG", "CH", "CI", "CK", "CL", "CM", "CN", "CO", "CR", "CU", "CV", "CW", "CY", "CZ",
	"DE", "DJ", "DK", "DM", "DO", "DZ",
	"EC", "EE", "EG", "ER", "ES", "ET",
	"FI", "FJ", "FK", "FM", "FO", "FR",
	"GA", "GB", "GD", "GE", "GF", "GG", "GH", "GI", "GL", "GM", "GN", "GP", "GQ", "GR", "GS", "GT", "GU", "GW", "GY",
	"HK", "HM", "HN", "HR", "HT", "HU",
	"ID", "IE", "IL", "IM", "IN", "IO", "IQ", "IR", "IS", "IT",
	"JE", "JM", "JO", "JP",
	"KE", "KG", "KH", "KI", "KM", "KN", "KP", "KR", "KW", "KY", "KZ",
	"LA", "LB", "LC", "LI", "LK", "LR", "LS", "LT", "LU", "LV", "LY",
	"MA", "MC", "MD", "ME", "MF", "MG", "MH", "MK", "ML", "MM", "MN", "MO", "MP", "MQ", "MR", "MS", "MT", "MU", "MV", "MW", "MX", "MY", "MZ",
	"NA", "NC", "NE", "NG", "NI", "NL", "NO", "NP", "NR", "NU", "NZ",
	"OM",
	"PA", "PE", "PF", "PG", "PH", "PK", "PL", "PM", "PN", "PR", "PS", "PT", "PW", "PY",
	"QA",
	"RE", "RO", "RS", "RU", "RW",
	"SA", "SB", "SC", "SD", "SE", "SG", "SH", "SI", "SJ", "SK", "SL", "SM", "SN", "SO", "SR", "SS", "ST", "SV", "SX", "SY", "SZ",
	"TC", "TD", "TG", "TH", "TJ", "TK", "TL", "TM", "TN", "TO", "TR", "TT", "TV", "TW", "TZ",
	"UA", "UG", "UM", "US", "UY", "UZ",
	"VA", "VC", "VE", "VG", "VI", "VN", "VU",
	"WF", "WS",
	"XK",
	"YE", "YT",
	"ZA", "ZM", "ZW",
}

var countrySet = func() map[string]struct{} {
	m := make(map[string]struct{}, len(countries))
	for _, c := range countries {
		m[c] = struct{}{}
	}
	return m
}()

var (
	loadOnce sync.Once
	starts   []uint32
	codes    []uint8
)

func load() {
	loadOnce.Do(func() {
		compressed, err := base64.StdEncoding.DecodeString(compressedB64)
		if err != nil {
			return
		}
		zr, err := gzip.NewReader(bytes.NewReader(compressed))
		if err != nil {
			return
		}
		raw, err := io.ReadAll(zr)
		if err != nil || len(raw)%5 != 0 {
			return
		}
		n := len(raw) / 5
		starts = make([]uint32, n)
		codes = make([]uint8, n)
		for i := 0; i < n; i++ {
			starts[i] = binary.BigEndian.Uint32(raw[i*5:])
			codes[i] = raw[i*5+4]
		}
	})
}

// Lookup returns the country code for a public IPv4 address string, or ""
// when the address is invalid, not IPv4, private/reserved, or unallocated.
func Lookup(ip string) string {
	ip = strings.TrimSpace(ip)
	parsed := net.ParseIP(ip)
	if parsed == nil {
		return ""
	}
	return LookupIP(parsed)
}

// LookupIP is Lookup for an already parsed address.
func LookupIP(ip net.IP) string {
	v4 := ip.To4()
	if v4 == nil {
		return ""
	}
	load()
	if len(starts) == 0 {
		return ""
	}
	n := binary.BigEndian.Uint32(v4)
	i := sort.Search(len(starts), func(i int) bool { return starts[i] > n }) - 1
	if i < 0 {
		return ""
	}
	c := codes[i]
	if c == 0 || int(c) > len(countries) {
		return ""
	}
	return countries[c-1]
}

// Normalize upper-cases and trims a manually entered country code.
func Normalize(code string) string {
	return strings.ToUpper(strings.TrimSpace(code))
}

// ValidCountryCode reports whether code (after Normalize) is a country
// code present in the embedded table. "" is not valid here; callers treat
// empty as "automatic" separately.
func ValidCountryCode(code string) bool {
	_, ok := countrySet[Normalize(code)]
	return ok
}
