package corecfg

import (
	"database/sql"
	"fmt"
	"strings"

	"liking/internal/db"
)

// ProvisionContext carries the round-level aggregates ProvisionUser
// needs. Server quota totals come from a full traffic_daily GROUP BY;
// computing them once per enforce round instead of once per user is
// O-B1. A nil context (or nil totals) makes ProvisionUser compute them
// itself, exactly as before.
type ProvisionContext struct {
	totals map[int64]db.TrafficSum
}

// NewProvisionContext snapshots the aggregates for one round. Errors
// are ignored the same way ProvisionUser ignores them: a failed totals
// query yields a nil map, which reads as zero usage.
func NewProvisionContext(d *sql.DB) *ProvisionContext {
	srvs, _ := db.ListServers(d)
	totals, _ := db.ServerQuotaTotals(d, srvs, db.ClockNow(d))
	return &ProvisionContext{totals: totals}
}

func ProvisionUser(d *sql.DB, u *db.User) ([]int64, error) {
	return provisionUser(d, u, nil)
}

// ProvisionUserWithContext is ProvisionUser with precomputed round
// aggregates; behaviour is otherwise identical.
func ProvisionUserWithContext(d *sql.DB, u *db.User, ctx *ProvisionContext) ([]int64, error) {
	return provisionUser(d, u, ctx)
}

func provisionUser(d *sql.DB, u *db.User, ctx *ProvisionContext) ([]int64, error) {
	var pkg *db.Package
	if u.PackageID != nil {
		p, err := db.GetPackage(d, *u.PackageID)
		if err == nil {
			pkg = p
		}
	}
	ok := db.UserAccessOK(u, pkg)
	ids, err := db.InboundIDsForUser(d, u)
	if err != nil {
		return nil, err
	}
	landings, err := db.AllLandingIDsForUser(d, u)
	if err != nil {
		return nil, err
	}
	ids = mergeIDs(ids, landings)
	existing, err := db.ListClientsByUser(d, u.ID)
	if err != nil {
		return nil, err
	}
	keep := map[int64]struct{}{}
	for _, id := range ids {
		keep[id] = struct{}{}
	}
	touched := map[int64]struct{}{}
	for _, c := range existing {
		if c == nil {
			continue
		}
		if _, ok := keep[c.InboundID]; ok {
			continue
		}
		if in, err := db.GetInbound(d, c.InboundID); err == nil && in != nil {
			touched[in.ServerID] = struct{}{}
		}
	}
	if err := db.DeleteClientsNotIn(d, u.ID, ids); err != nil {
		return nil, err
	}
	var totals map[int64]db.TrafficSum
	if ctx != nil && ctx.totals != nil {
		totals = ctx.totals
	} else {
		srvs, _ := db.ListServers(d)
		totals, _ = db.ServerQuotaTotals(d, srvs, db.ClockNow(d))
	}
	for _, iid := range ids {
		in, err := db.GetInbound(d, iid)
		if err != nil {
			continue
		}
		if !UserFacing(in.Profile) {
			if in.OwnerUserID == u.ID && in.Profile == ProfilePortForward {
				if err := ensureOwnerPortClient(d, u, in, ok); err != nil {
					return nil, err
				}
				touched[in.ServerID] = struct{}{}
			}
			continue
		}
		created := false
		c, err := db.GetClient(d, in.ID, u.ID)
		if err == sql.ErrNoRows {
			if in.Profile == ProfileWireGuard {
				var peers []*db.Client
				peers, err = db.ListClientsByInbound(d, in.ID)
				if err != nil {
					return nil, err
				}
				c, err = NewWireGuardClient(u, in, peers)
			} else {
				c, err = newClient(u, in)
			}
			if err != nil {
				return nil, err
			}
			created = true
		} else if err != nil {
			return nil, err
		}
		srv, _ := db.GetServer(d, in.ServerID)
		used := totals[in.ServerID]
		over := db.ServerOverQuota(srv, used.Up+used.Down)
		wantEnabled := ok && in.Enabled && !over
		wantEmail := db.EmailFor(u.ID, in.ID)
		wantUser := c.Username
		if in.Profile == ProfileMieru {
			wantUser = wantEmail
		}
		// Always mark the server. Speed limit and site filter live on the
		// user row; skipping here meant saving 访问限制 never pushed xray.
		touched[in.ServerID] = struct{}{}
		if exitID := WGExitServerID(in); exitID != 0 && exitID != in.ServerID {
			touched[exitID] = struct{}{}
		}
		rekeyed := false
		if in.Profile == ProfileSS2022 && !ssPasswordOK(c.Password, SSKeyLen(ParseSettings(in.Settings).String("method"))) {
			pw, err := RandomBase64(SSKeyLen(ParseSettings(in.Settings).String("method")))
			if err != nil {
				return nil, err
			}
			c.Password = pw
			rekeyed = true
		}
		if !created && !rekeyed && c.Enabled == wantEnabled && c.Email == wantEmail && c.Username == wantUser {
			continue
		}
		c.Enabled = wantEnabled
		c.Email = wantEmail
		if in.Profile == ProfileMieru {
			c.Username = wantUser
		}
		if err := db.UpsertClient(d, c); err != nil {
			return nil, err
		}
	}
	out := make([]int64, 0, len(touched))
	for id := range touched {
		out = append(out, id)
	}
	return out, nil
}

func ensureOwnerPortClient(d *sql.DB, u *db.User, in *db.Inbound, accessOK bool) error {
	if u == nil || in == nil || in.OwnerUserID != u.ID {
		return nil
	}
	want := accessOK && in.Enabled
	email := db.EmailFor(u.ID, in.ID)
	c, err := db.GetClient(d, in.ID, u.ID)
	if err == sql.ErrNoRows {
		c = &db.Client{
			InboundID: in.ID,
			UserID:    u.ID,
			Email:     email,
			Enabled:   want,
		}
		return db.UpsertClient(d, c)
	}
	if err != nil {
		return err
	}
	if c.Enabled == want && c.Email == email {
		return nil
	}
	c.Enabled = want
	c.Email = email
	return db.UpsertClient(d, c)
}

func newClient(u *db.User, in *db.Inbound) (*db.Client, error) {
	if in != nil && !UserFacing(in.Profile) {
		return nil, fmt.Errorf("该入站没有用户")
	}
	c := &db.Client{
		InboundID: in.ID,
		UserID:    u.ID,
		Email:     db.EmailFor(u.ID, in.ID),
		Enabled:   true,
	}
	st := ParseSettings(in.Settings)
	switch in.Profile {
	case ProfileMieru:
		c.Username = db.EmailFor(u.ID, in.ID)
		pw, err := RandomHex(8)
		if err != nil {
			return nil, err
		}
		c.Password = pw
	case ProfileSOCKS5:
		c.Username = db.EmailFor(u.ID, in.ID)
		pw, err := RandomHex(16)
		if err != nil {
			return nil, err
		}
		c.Password = pw
	case ProfileTrojanTLS, ProfileAnyTLS, ProfileHysteria2:
		pw, err := RandomHex(16)
		if err != nil {
			return nil, err
		}
		c.Password = pw
	case ProfileSS2022:
		pw, err := RandomBase64(SSKeyLen(st.String("method")))
		if err != nil {
			return nil, err
		}
		c.Password = pw
	case ProfileWireGuard:
		return nil, fmt.Errorf("WireGuard 客户端要分配隧道地址")
	default:
		id, err := NewUUID()
		if err != nil {
			return nil, err
		}
		c.UUID = id
	}
	return c, nil
}

func ProvisionAll(d *sql.DB) ([]int64, error) {
	users, err := db.ListUsers(d)
	if err != nil {
		return nil, err
	}
	seen := map[int64]struct{}{}
	for _, u := range users {
		ids, err := ProvisionUser(d, u)
		if err != nil {
			return nil, err
		}
		for _, id := range ids {
			seen[id] = struct{}{}
		}
	}
	out := make([]int64, 0, len(seen))
	for id := range seen {
		out = append(out, id)
	}
	return out, nil
}

func IsRelayEmail(email string) bool {
	return strings.HasPrefix(email, "relay.")
}

func mergeIDs(a, b []int64) []int64 {
	seen := map[int64]struct{}{}
	out := make([]int64, 0, len(a)+len(b))
	for _, id := range append(append([]int64{}, a...), b...) {
		if id <= 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		out = append(out, id)
	}
	return out
}
