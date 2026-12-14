package server

import (
	"database/sql"

	"liking/internal/db"
)

// trafficAssembleInput is one resolved traffic delta to bill: the
// user, the inbound it arrived on, and the raw byte counts.
type trafficAssembleInput struct {
	User     *db.User
	In       *db.Inbound
	Up, Down int64
	// Live records the raw delta in the returned live-rate map.
	Live bool
}

type trafficAssembleResult struct {
	Items   []db.TrafficWrite
	Live    map[int64]map[int64]liveBytes
	Touched map[int64]struct{}
	// OK[i] reports whether input i passed the billBytes sanity
	// checks. Callers decide what a failed input means for their own
	// bookkeeping (the stats path skips it; the WireGuard path still
	// advances its kernel cursor).
	OK []bool
}

// assembleTrafficWrites is the single billing assembly shared by the
// stats path (hub.applySamples) and the WireGuard path
// (hub.applyWGPeers) — v0.11.0 #15. The two used to carry near-copy
// implementations whose multiplier rules had already drifted apart:
// the stats path bills a user-owned relay inbound at its ENTRY
// inbound's multiplier (chain-entry rule), the WG path used the
// inbound's own id. The chain-entry rule is the correct one and is
// now the only one; for platform inbounds (owner 0, which includes
// every WireGuard inbound) it reduces to the inbound's own id, so the
// WG path's numbers do not change.
//
// Only the assembly is shared, never the persistence: the stats path
// writes with frame idempotency, the WG path couples writes to its
// kernel-cursor save, and those semantics stay with the callers.
//
// alwaysAppend mirrors the stats path, which records a TrafficWrite
// even when both billed counts round to zero; the WG path passes
// false and only records non-zero writes.
func assembleTrafficWrites(d *sql.DB, inputs []trafficAssembleInput, alwaysAppend bool) trafficAssembleResult {
	res := trafficAssembleResult{
		Live:    map[int64]map[int64]liveBytes{},
		Touched: map[int64]struct{}{},
		OK:      make([]bool, len(inputs)),
	}
	pkgCache := map[int64]*db.Package{}
	pkgSeen := map[int64]struct{}{}
	for i, in := range inputs {
		u, ib := in.User, in.In
		mult := 1.0
		if u.PackageID != nil {
			pid := *u.PackageID
			if _, ok := pkgSeen[pid]; !ok {
				pkgSeen[pid] = struct{}{}
				if p, err := db.GetPackage(d, pid); err == nil {
					pkgCache[pid] = p
				}
			}
			billID := ib.ID
			if ib.OwnerUserID != 0 && ib.EntryInboundID != 0 {
				billID = ib.EntryInboundID
			}
			mult = db.PackageMultiplier(pkgCache[pid], billID)
		}
		upB, okUp := billBytes(in.Up, mult)
		downB, okDown := billBytes(in.Down, mult)
		if !okUp || !okDown {
			continue
		}
		res.OK[i] = true
		if in.Live {
			byIn := res.Live[u.ID]
			if byIn == nil {
				byIn = map[int64]liveBytes{}
				res.Live[u.ID] = byIn
			}
			a := byIn[ib.ID]
			a.up += in.Up
			a.down += in.Down
			byIn[ib.ID] = a
		}
		if alwaysAppend || upB != 0 || downB != 0 {
			res.Items = append(res.Items, db.TrafficWrite{
				UserID:     u.ID,
				InboundID:  ib.ID,
				BilledUp:   upB,
				BilledDown: downB,
				RawUp:      in.Up,
				RawDown:    in.Down,
			})
			res.Touched[u.ID] = struct{}{}
		}
	}
	return res
}
