package server

import (
	"context"
	"log"
	"strings"
	"sync"
	"time"

	"liking/internal/certs"
	"liking/internal/corecfg"
	"liking/internal/db"
)

// applyWait is how long a save request waits for the background push.
// A healthy agent answers well inside this. A stuck agent must not hold the HTTP call.
const applyWait = 2 * time.Second

func (s *Server) lockServer(id int64) *sync.Mutex {
	v, _ := s.pushMu.LoadOrStore(id, &sync.Mutex{})
	return v.(*sync.Mutex)
}

func (s *Server) pushServer(id int64) error {
	mu := s.lockServer(id)
	mu.Lock()
	defer mu.Unlock()

	b, err := corecfg.Build(s.DB, id)
	if err != nil {
		_ = db.SetServerApplyError(s.DB, id, err)
		return err
	}
	storedRev, lastErr := "", ""
	if srv, gerr := db.GetServer(s.DB, id); gerr == nil && srv != nil {
		storedRev, lastErr = srv.ConfigRev, srv.LastError
	}
	_, force := s.pushForce.LoadAndDelete(id)
	// Unchanged config must not be pushed. Apply still rewrites nftables, and
	// a flapping core JSON restarts xray and drops every connection.
	if skipUnchangedApply(force, s.Hub.IsOnline(id), storedRev, b.Rev, lastErr) {
		return nil
	}
	if !s.Hub.IsOnline(id) {
		_ = db.SetServerRev(s.DB, id, b.Rev)
		return nil
	}
	var applyErr error
	for i := 0; i < 3; i++ {
		applyErr = s.Hub.SendApply(id, b.Apply)
		if applyErr == nil {
			break
		}
		if !transientApplyErr(applyErr) {
			break
		}
		time.Sleep(time.Duration(i+1) * 400 * time.Millisecond)
	}
	if applyErr != nil {
		_ = db.SetServerApplyError(s.DB, id, applyErr)
		return applyErr
	}
	_ = db.SetServerApplyError(s.DB, id, nil)
	return db.SetServerRev(s.DB, id, b.Rev)
}

func skipUnchangedApply(force, online bool, storedRev, builtRev, lastErr string) bool {
	if force || !online || lastErr != "" || storedRev == "" {
		return false
	}
	return storedRev == builtRev
}

func transientApplyErr(err error) bool {
	if err == nil {
		return false
	}
	msg := err.Error()
	// 回复超时不要重试。每次等待本身就是 2 分钟，再试两次会把后台下发拖到 6 分钟。
	return strings.Contains(msg, "连接在回复前断开") ||
		strings.Contains(msg, "not connected")
}

func (s *Server) syncServers(ids ...int64) {
	seen := map[int64]struct{}{}
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if _, ok := seen[id]; ok {
			continue
		}
		seen[id] = struct{}{}
		s.kickSync(id)
	}
}

func (s *Server) kickSync(id int64) {
	s.kickMu.Lock()
	s.kickWant[id] = true
	if s.kickRun[id] {
		s.kickMu.Unlock()
		return
	}
	s.kickRun[id] = true
	s.kickMu.Unlock()
	go s.syncLoop(id)
}

func (s *Server) syncLoop(id int64) {
	var last string
	for {
		s.kickMu.Lock()
		if !s.kickWant[id] {
			// v0.11.0 #20: drop the bookkeeping entries entirely
			// instead of leaving false entries per server forever
			// (syncIdle reads absent keys as false, same result).
			delete(s.kickWant, id)
			delete(s.kickRun, id)
			s.kickMu.Unlock()
			return
		}
		s.kickWant[id] = false
		s.kickMu.Unlock()
		err := s.pushServer(id)
		if err != nil {
			err = s.recoverBusyPorts(id, err)
		}
		if err != nil {
			msg := err.Error()
			if msg != last {
				log.Printf("sync server %d: %v", id, err)
				last = msg
			}
		} else {
			last = ""
		}
	}
}

func (s *Server) recoverBusyPorts(id int64, applyErr error) error {
	if applyErr == nil {
		return nil
	}
	ports := parseBusyPorts(applyErr.Error())
	if len(ports) == 0 {
		return applyErr
	}
	n, err := db.DisableInboundsOnPorts(s.DB, id, ports)
	if err != nil || n == 0 {
		return applyErr
	}
	if _, err := corecfg.ProvisionAll(s.DB); err != nil {
		return err
	}
	return s.pushServer(id)
}

func (s *Server) syncIdle(ids []int64) bool {
	s.kickMu.Lock()
	defer s.kickMu.Unlock()
	for _, id := range ids {
		if id == 0 {
			continue
		}
		if s.kickWant[id] || s.kickRun[id] {
			return false
		}
	}
	return true
}

func (s *Server) waitSyncIdle(ids []int64, timeout time.Duration) bool {
	deadline := time.Now().Add(timeout)
	for {
		if s.syncIdle(ids) {
			return true
		}
		if !time.Now().Before(deadline) {
			return false
		}
		time.Sleep(15 * time.Millisecond)
	}
}

func (s *Server) syncAll() {
	list, err := db.ListServers(s.DB)
	if err != nil {
		return
	}
	ids := make([]int64, 0, len(list))
	for _, x := range list {
		ids = append(ids, x.ID)
	}
	s.syncServers(ids...)
}

func (s *Server) provisionAndSyncUser(u *db.User) {
	if u == nil {
		return
	}
	ids, err := corecfg.ProvisionUser(s.DB, u)
	if err != nil {
		log.Printf("provision user %d: %v", u.ID, err)
		return
	}
	s.syncServers(ids...)
}

func (s *Server) enforceLoop() {
	ticker := time.NewTicker(30 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-ticker.C:
			s.enforceOnce()
		}
	}
}

func (s *Server) enforceOnce() {
	users, err := db.ListUsers(s.DB)
	if err != nil {
		return
	}
	touched := map[int64]struct{}{}
	nowT := db.ClockNow(s.DB)
	now := nowT.Unix()
	// O-B1: server list + quota totals are round-level aggregates;
	// compute them once here instead of inside every ProvisionUser.
	provCtx := corecfg.NewProvisionContext(s.DB)
	for _, u := range users {
		if u.Role == "admin" {
			// Admin clients are provisioned on inbound changes and 用户页, not every 30s.
			continue
		}
		var pkg *db.Package
		if u.PackageID != nil {
			pkg = provCtx.Package(s.DB, *u.PackageID)
		}
		if shouldResetAt(u, pkg, nowT) {
			// BUG-06: if the reset did not land, the in-memory user
			// must not be treated as reset — ProvisionUser would
			// re-enable a user the DB still counts as over quota,
			// and the two would fight every round. Skip this user
			// for this round instead.
			if err := db.ResetUserTraffic(s.DB, u.ID); err != nil {
				log.Printf("enforce: reset traffic user %d: %v (skipped this round)", u.ID, err)
				continue
			}
			u.UsedUp, u.UsedDown = 0, 0
			u.CycleStart = now
		}
		ids, err := corecfg.ProvisionUserWithContext(s.DB, u, provCtx)
		if err != nil {
			continue
		}
		for _, id := range ids {
			touched[id] = struct{}{}
		}
	}
	var ids []int64
	for id := range touched {
		ids = append(ids, id)
	}
	s.syncServers(ids...)
	_ = db.DeleteExpiredSessions(s.DB)
}

func (s *Server) certRenewLoop() {
	timer := time.NewTimer(90 * time.Second)
	defer timer.Stop()
	ticker := time.NewTicker(12 * time.Hour)
	defer ticker.Stop()
	for {
		select {
		case <-s.stop:
			return
		case <-timer.C:
			s.renewDueCerts()
		case <-ticker.C:
			s.renewDueCerts()
		}
	}
}

func (s *Server) renewDueCerts() {
	ids, err := db.ListCertIDsDueRenew(s.DB, time.Now().Add(30*24*time.Hour).Unix())
	if err != nil || len(ids) == 0 {
		return
	}
	changed := false
	for _, id := range ids {
		cur, err := db.GetCert(s.DB, id)
		if err != nil || cur.Source != "acme-cf" {
			continue
		}
		_, err = s.issueACME(context.Background(), id, cur.Name, certs.SplitNames(cur.Domains), cur.AcmeEmail)
		if err != nil {
			_ = db.SetCertError(s.DB, id, err.Error())
			log.Printf("renew cert %d: %v", id, err)
			continue
		}
		changed = true
	}
	if changed {
		s.syncAll()
	}
}

func shouldResetAt(u *db.User, pkg *db.Package, t time.Time) bool {
	if u == nil {
		return false
	}
	day := 0
	cycle := 0
	if pkg != nil {
		day = pkg.ResetDay
		cycle = pkg.CycleDays
	}
	if u.TrafficResetDay > 0 {
		day = u.TrafficResetDay
	}
	if day > 0 {
		// Reset at the billing boundary, then catch up if that calendar day was
		// missed. Same-month cycle_start used to skip the reset day entirely
		// when the account was opened or the package was bound earlier that month.
		boundary := db.MonthResetStart(t, day)
		if boundary.IsZero() || t.Before(boundary) {
			return false
		}
		if u.CycleStart <= 0 {
			// No recorded cycle. Wait for this month's reset instant so the
			// tail of an unknown previous cycle is not cleared early.
			thisMonth := time.Date(t.Year(), t.Month(), db.ResetDayOn(t, day), 0, 0, 0, 0, t.Location())
			return !t.Before(thisMonth)
		}
		return time.Unix(u.CycleStart, 0).Before(boundary)
	}
	if cycle > 0 && u.CycleStart > 0 {
		return t.Unix() >= u.CycleStart+int64(cycle)*86400
	}
	return false
}
