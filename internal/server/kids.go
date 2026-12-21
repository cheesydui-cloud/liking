package server

import (
	"crypto/sha256"
	"database/sql"
	"encoding/base64"
	"encoding/hex"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
)

// kids external source (v0.12.0). The admin's other panel (kids) keeps
// running standalone; liking only consumes its subscription URL. The
// syncer polls that URL, parses the share-URI list into an external
// node pool, and stores a snapshot in settings. Design decisions (the
// v4 spec left these to implementation):
//
//   - Identity / dedup: a node's key is the SHA-256 of its exact URI.
//     Same URI after a kids-side rename keeps the key (the display name
//     follows the snapshot); a changed URI is a new node and the old
//     key turns "delisted" — it stays in the admin's personal list,
//     labelled, and drops out of the generated subscription.
//   - Unavailable reason: derived only from snapshot presence. With no
//     kids info API configured we never invent reasons like "expired";
//     a missing node is labelled 「kids 订阅里已下架」.
//   - Latency: external nodes show no latency. A subscription URL
//     carries no latency data and liking does not probe other panels'
//     nodes; only presence/status and the sync time are displayed.
//   - Traffic: external nodes never enter liking's traffic accounting
//     or billing. List counts include them; traffic figures never do.
//   - Sync failure: the last good snapshot is kept and marked stale;
//     the local list and subscription generation are unaffected.

const (
	settingKidsSubURL  = "kids_sub_url"
	settingKidsPool    = "kids_pool"
	kidsSyncInterval   = 10 * time.Minute
	kidsFetchTimeout   = 15 * time.Second
	kidsMaxBodyBytes   = 4 << 20
	kidsStaleAfter     = 5 * time.Minute
)

type kidsNode struct {
	FP     string `json:"fp"`
	Name   string `json:"name"`
	Scheme string `json:"scheme"`
	Host   string `json:"host"`
	Port   int    `json:"port"`
	URI    string `json:"uri"`
}

type kidsSnapshot struct {
	LastOKAt  int64              `json:"last_ok_at"`
	LastTryAt int64              `json:"last_try_at"`
	OK        bool               `json:"ok"`
	Error     string             `json:"error,omitempty"`
	Nodes     []kidsNode         `json:"nodes"`
	Known     map[string]kidsNode `json:"known"`
}

func kidsSubURL(d *sql.DB) string {
	v, _ := db.GetSetting(d, settingKidsSubURL)
	return strings.TrimSpace(v)
}

// kidsSubHost exposes only the host of the configured URL for the
// settings page; the full URL carries a subscription token and is
// never sent back to the browser (same treatment as the CF token).
func kidsSubHost(d *sql.DB) string {
	raw := kidsSubURL(d)
	if raw == "" {
		return ""
	}
	if u, err := url.Parse(raw); err == nil && u != nil {
		return u.Host
	}
	return ""
}

func loadKidsSnapshot(d *sql.DB) kidsSnapshot {
	snap := kidsSnapshot{Nodes: []kidsNode{}, Known: map[string]kidsNode{}}
	raw, _ := db.GetSetting(d, settingKidsPool)
	if strings.TrimSpace(raw) == "" {
		return snap
	}
	_ = json.Unmarshal([]byte(raw), &snap)
	if snap.Nodes == nil {
		snap.Nodes = []kidsNode{}
	}
	if snap.Known == nil {
		snap.Known = map[string]kidsNode{}
	}
	return snap
}

func saveKidsSnapshot(d *sql.DB, snap kidsSnapshot) error {
	raw, err := json.Marshal(snap)
	if err != nil {
		return err
	}
	return db.SetSetting(d, settingKidsPool, string(raw))
}

func (snap kidsSnapshot) nodeByFP(fp string) (kidsNode, bool) {
	for _, n := range snap.Nodes {
		if n.FP == fp {
			return n, true
		}
	}
	return kidsNode{}, false
}

func (snap kidsSnapshot) knownByFP(fp string) (kidsNode, bool) {
	if n, ok := snap.nodeByFP(fp); ok {
		return n, true
	}
	n, ok := snap.Known[fp]
	return n, ok
}

// kidsFingerprint is the stable identity of an external node.
func kidsFingerprint(uri string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(uri)))
	return hex.EncodeToString(sum[:])
}

// parseKidsSubBody parses a subscription response body (base64 blob or
// plain text) into external nodes. Lines without "://" are ignored, so
// a Clash YAML or sing-box JSON body yields zero nodes and the sync
// reports an error instead of silently importing garbage.
func parseKidsSubBody(body []byte) []kidsNode {
	text := strings.TrimSpace(string(body))
	if decoded, ok := decodeSubBase64(text); ok {
		text = decoded
	}
	var out []kidsNode
	seen := map[string]struct{}{}
	for _, line := range strings.Split(text, "\n") {
		line = strings.TrimSpace(line)
		if line == "" || !strings.Contains(line, "://") {
			continue
		}
		fp := kidsFingerprint(line)
		if _, dup := seen[fp]; dup {
			continue
		}
		seen[fp] = struct{}{}
		out = append(out, parseKidsURI(line, fp))
	}
	return out
}

func decodeSubBase64(s string) (string, bool) {
	compact := strings.Map(func(r rune) rune {
		if r == '\n' || r == '\r' || r == ' ' || r == '\t' {
			return -1
		}
		return r
	}, s)
	if compact == "" {
		return "", false
	}
	for _, enc := range []*base64.Encoding{base64.StdEncoding, base64.URLEncoding, base64.RawStdEncoding, base64.RawURLEncoding} {
		if b, err := enc.DecodeString(compact); err == nil && len(b) > 0 {
			txt := string(b)
			if strings.Contains(txt, "://") {
				return txt, true
			}
		}
	}
	return "", false
}

func parseKidsURI(uri, fp string) kidsNode {
	n := kidsNode{FP: fp, URI: uri}
	scheme, rest := "", uri
	if i := strings.Index(uri, "://"); i > 0 {
		scheme = strings.ToLower(uri[:i])
		rest = uri[i+3:]
	}
	n.Scheme = scheme
	switch scheme {
	case "vmess":
		if t, err := corecfg.ParseVMessURI(uri); err == nil {
			n.Name = t.Name
			n.Host = t.Host
			n.Port = t.Port
		}
	case "ss":
		if t, err := corecfg.ParseShareURI(uri); err == nil {
			n.Name = t.Name
			n.Host = t.Host
			n.Port = t.Port
		}
	default:
		if u, err := url.Parse(uri); err == nil && u != nil {
			n.Host = u.Hostname()
			if p := u.Port(); p != "" {
				n.Port, _ = strconv.Atoi(p)
			}
			if frag := strings.TrimSpace(u.Fragment); frag != "" {
				if dec, err := url.QueryUnescape(frag); err == nil {
					n.Name = strings.TrimSpace(dec)
				} else {
					n.Name = frag
				}
			}
		}
	}
	if n.Name == "" {
		if n.Host != "" && n.Port > 0 {
			n.Name = fmt.Sprintf("%s %s:%d", strings.ToUpper(scheme), n.Host, n.Port)
		} else {
			n.Name = strings.ToUpper(scheme) + " 节点"
		}
	}
	_ = rest
	return n
}

// syncKidsNow fetches the configured kids subscription URL once and
// updates the stored snapshot. A failed fetch keeps the previous node
// list and only records the failure.
func (s *Server) syncKidsNow() kidsSnapshot {
	// Serialize fetches: while a slow/hung kids source is in flight,
	// stale checks from page loads would otherwise pile up duplicate
	// fetch+save goroutines racing on the same snapshot.
	s.kidsSyncMu.Lock()
	defer s.kidsSyncMu.Unlock()
	d := s.DB
	snap := loadKidsSnapshot(d)
	rawURL := kidsSubURL(d)
	snap.LastTryAt = time.Now().Unix()
	if rawURL == "" {
		snap.OK = false
		snap.Error = "未配置 kids 订阅 URL"
		_ = saveKidsSnapshot(d, snap)
		return snap
	}
	nodes, err := fetchKidsSub(rawURL)
	if err != nil {
		snap.OK = false
		snap.Error = err.Error()
		_ = saveKidsSnapshot(d, snap)
		return snap
	}
	snap.OK = true
	snap.Error = ""
	snap.LastOKAt = snap.LastTryAt
	snap.Nodes = nodes
	if snap.Known == nil {
		snap.Known = map[string]kidsNode{}
	}
	for _, n := range nodes {
		snap.Known[n.FP] = n
	}
	_ = saveKidsSnapshot(d, snap)
	return snap
}

func fetchKidsSub(rawURL string) ([]kidsNode, error) {
	u, err := url.Parse(strings.TrimSpace(rawURL))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Host == "" {
		return nil, fmt.Errorf("kids 订阅 URL 无效")
	}
	client := &http.Client{Timeout: kidsFetchTimeout}
	req, err := http.NewRequest(http.MethodGet, rawURL, nil)
	if err != nil {
		return nil, err
	}
	// A neutral client UA: subscription services answer unknown agents
	// with the base64 URI list, which is the format we parse.
	req.Header.Set("User-Agent", "v2rayN/6.46")
	resp, err := client.Do(req)
	if err != nil {
		return nil, fmt.Errorf("拉取 kids 订阅失败: %v", err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		return nil, fmt.Errorf("拉取 kids 订阅失败: HTTP %d", resp.StatusCode)
	}
	body, err := io.ReadAll(io.LimitReader(resp.Body, kidsMaxBodyBytes))
	if err != nil {
		return nil, fmt.Errorf("读取 kids 订阅失败: %v", err)
	}
	nodes := parseKidsSubBody(body)
	if len(nodes) == 0 {
		return nil, fmt.Errorf("kids 订阅里没解析到节点（需要通用 URI 格式订阅）")
	}
	return nodes, nil
}

// kidsSyncLoop keeps the external pool fresh while a URL is configured.
func (s *Server) kidsSyncLoop() {
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			if s.DB == nil || kidsSubURL(s.DB) == "" {
				continue
			}
			snap := loadKidsSnapshot(s.DB)
			if snap.LastTryAt > 0 && time.Since(time.Unix(snap.LastTryAt, 0)) < kidsSyncInterval {
				continue
			}
			s.syncKidsNow()
		}
	}
}

// kidsSyncIfStale triggers a background refresh when the snapshot is
// older than kidsStaleAfter; the caller keeps serving the snapshot.
func (s *Server) kidsSyncIfStale() {
	if s.DB == nil || kidsSubURL(s.DB) == "" {
		return
	}
	snap := loadKidsSnapshot(s.DB)
	if snap.LastTryAt > 0 && time.Since(time.Unix(snap.LastTryAt, 0)) < kidsStaleAfter {
		return
	}
	go s.syncKidsNow()
}

// kidsStatusJSON is the sync state block the self-use page renders.
func kidsStatusJSON(d *sql.DB) map[string]any {
	snap := loadKidsSnapshot(d)
	configured := kidsSubURL(d) != ""
	stale := snap.LastOKAt > 0 && time.Since(time.Unix(snap.LastOKAt, 0)) > kidsSyncInterval
	return map[string]any{
		"configured": configured,
		"ok":         snap.OK,
		"error":      snap.Error,
		"last_ok_at": snap.LastOKAt,
		"last_try_at": snap.LastTryAt,
		"stale":      stale,
		"count":      len(snap.Nodes),
	}
}
