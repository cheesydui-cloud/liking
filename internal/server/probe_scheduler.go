package server

import (
	"database/sql"
	"errors"
	"log"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"sync"
	"sync/atomic"
	"time"

	"liking/internal/corecfg"
	"liking/internal/db"
)

// Automatic scheduled probing (v0.9.0). Stage 3 persisted manual probe
// results, but nothing re-tested anything on its own, so transit cards
// sat at "未检测" until someone clicked probe. This scheduler re-runs
// the exact manual paths on an interval so the duty desk, the transit
// pages and the node cards always reflect the latest state:
//
//   - Transit chains: chain / port-forward inbounds and traffic
//     forwards, via probeInboundReach / probeTrafficReach — agents
//     dial each hop along the real user path.
//   - Node inbounds: every enabled node inbound (exclusions —
//     port-forwards, WireGuard, pure-UDP, disabled — are documented
//     on collectNodeJobs) via probeInboundListen, the same panel-side
//     listen dial as the manual listen-probe, recorded as
//     ProbeTargetNode samples.
//
// Both batches share one round, one switch (probe_auto_enabled) and
// one interval (probe_interval_min, default 5). Concurrency is capped
// separately per batch (probeChainConc / probeNodeConc) so a slow
// batch cannot starve the other; a round that overruns
// probeRoundTimeout skips its remaining targets instead of piling work
// onto the next round, and the loop is single-goroutine so rounds can
// never overlap.

const (
	settingProbeAutoEnabled = "probe_auto_enabled"
	settingProbeIntervalMin = "probe_interval_min"

	defaultProbeIntervalMin = 5
	minProbeIntervalMin     = 1
	maxProbeIntervalMin     = 60

	probeTickInterval = time.Minute // scheduler wake-up cadence
	probeChainTimeout = 45 * time.Second
	probeRoundTimeout = 10 * time.Minute
	probeChainConc    = 4 // chains in flight at once (fillReach caps segments at 4 too)
	probeNodeConc     = 4 // node listen dials in flight at once (each dial caps at 4s)

	// nodeOfflineText is the error text of the down sample recorded
	// for a node whose instance is offline (see probeScheduledNode).
	nodeOfflineText = "实例不在线"
)

var errProbeAborted = errors.New("探测已取消")

// clampProbeIntervalMin bounds the admin-supplied interval to 1–60
// minutes so a typo can neither hammer agents nor silence probing.
func clampProbeIntervalMin(n int) int {
	if n < minProbeIntervalMin {
		return minProbeIntervalMin
	}
	if n > maxProbeIntervalMin {
		return maxProbeIntervalMin
	}
	return n
}

// probeAutoEnabledSetting reads the on/off switch; default on. Reads go
// through db.GetSetting, i.e. the O-B5 process-local settings cache —
// SetSetting writes through to that cache, so a settings save takes
// effect on the very next scheduler tick with no invalidation step.
func probeAutoEnabledSetting(d *sql.DB) bool {
	v, err := db.GetSetting(d, settingProbeAutoEnabled)
	if err != nil {
		return true
	}
	switch strings.ToLower(strings.TrimSpace(v)) {
	case "0", "false", "off", "no":
		return false
	}
	return true
}

// probeIntervalMinutesSetting reads the interval, defaulting to 5
// minutes and clamped to 1–60. Unreadable/unparseable values fall back
// to the default (db.SettingInt already falls back on parse errors).
func probeIntervalMinutesSetting(d *sql.DB) int {
	if d == nil {
		return defaultProbeIntervalMin
	}
	return clampProbeIntervalMin(db.SettingInt(d, settingProbeIntervalMin, defaultProbeIntervalMin))
}

// probeIntervalSettingValue formats an interval for storage; kept next
// to the reader so the write/read pair cannot drift.
func probeIntervalSettingValue(minutes int) string {
	return strconv.Itoa(clampProbeIntervalMin(minutes))
}

// probeDue reports whether a round is due: never run yet, or the
// interval has fully elapsed since the last round started.
func probeDue(last time.Time, interval time.Duration, now time.Time) bool {
	if last.IsZero() {
		return true
	}
	return !now.Before(last.Add(interval))
}

// probeSchedulerLoop ticks once a minute and runs a round whenever the
// configured interval has elapsed. It exits on s.stop like the other
// background loops started in New.
func (s *Server) probeSchedulerLoop() {
	ticker := time.NewTicker(probeTickInterval)
	defer ticker.Stop()
	var lastRun time.Time
	for {
		select {
		case <-s.stop:
			return
		case now := <-ticker.C:
			if s.DB == nil || !probeAutoEnabledSetting(s.DB) {
				continue
			}
			interval := time.Duration(probeIntervalMinutesSetting(s.DB)) * time.Minute
			if !probeDue(lastRun, interval, now) {
				continue
			}
			lastRun = now
			s.runProbeRound()
		}
	}
}

// probeJob is one chain to test in a round.
type probeJob struct {
	targetType string
	targetID   int64
	run        func() ([]reachSeg, error)
}

// collectProbeJobs snapshots this round's chain targets: every chain
// inbound (LineKind "chain" or an exit URI), every port-forward
// inbound, and every traffic forward.
func (s *Server) collectProbeJobs() []probeJob {
	inbounds, err := db.ListInbounds(s.DB)
	if err != nil {
		log.Printf("server: probe round: list inbounds: %v", err)
		return nil
	}
	return s.collectProbeJobsFrom(inbounds)
}

// collectProbeJobsFrom is collectProbeJobs over a shared round
// snapshot (v0.11.0 #20: the round used to ListInbounds twice —
// once here, once for node jobs).
func (s *Server) collectProbeJobsFrom(inbounds []*db.Inbound) []probeJob {
	var jobs []probeJob
	for _, in := range inbounds {
		if in == nil {
			continue
		}
		if in.Profile != corecfg.ProfilePortForward && in.LineKind != "chain" && strings.TrimSpace(in.ExitURI) == "" {
			continue
		}
		in := in
		jobs = append(jobs, probeJob{
			targetType: db.ProbeTargetHopInbound,
			targetID:   in.ID,
			run:        func() ([]reachSeg, error) { return s.probeInboundReach(in) },
		})
	}
	if forwards, err := db.ListTrafficForwards(s.DB); err == nil {
		for _, fw := range forwards {
			if fw == nil {
				continue
			}
			fw := fw
			jobs = append(jobs, probeJob{
				targetType: db.ProbeTargetHopTraffic,
				targetID:   fw.ID,
				run:        func() ([]reachSeg, error) { return s.probeTrafficReach(fw) },
			})
		}
	} else {
		log.Printf("server: probe round: list traffic forwards: %v", err)
	}
	return jobs
}

// collectNodeJobs snapshots this round's node targets: every enabled
// inbound that is a node — i.e. all inbounds except:
//
//   - disabled inbounds: a node the admin turned off must not be
//     probed or accumulate samples.
//   - port-forwards: not nodes; already covered by the chain batch as
//     hop targets.
//   - WireGuard: final rule — WG nodes stay manual-only. The WG listen
//     probe records no probe sample at all (NEW-07 —
//     probeWireGuardListen only answers the manual HTTP request), so
//     scheduling it would produce no state and node cards show no
//     automatic latency for WG. No sample is ever fabricated for it.
//   - pure-UDP nodes (inboundReachProto == "udp": Hysteria2, Mieru in
//     UDP transport mode): the node probe is a TCP dial, which cannot
//     confirm a UDP listener — dialing would record a false down
//     every round and shred the node's availability. Same rule as
//     UDP segments on chains (reachUDP is never recorded, not even
//     the offline补记): skip, no sample. tcp+udp nodes (SOCKS5, Mieru
//     default) have a real TCP listener and stay in.
func (s *Server) collectNodeJobs() []*db.Inbound {
	inbounds, err := db.ListInbounds(s.DB)
	if err != nil {
		log.Printf("server: probe round: list inbounds for nodes: %v", err)
		return nil
	}
	return s.collectNodeJobsFrom(inbounds)
}

func (s *Server) collectNodeJobsFrom(inbounds []*db.Inbound) []*db.Inbound {
	out := make([]*db.Inbound, 0, len(inbounds))
	for _, in := range inbounds {
		if in == nil || !in.Enabled {
			continue
		}
		if in.Profile == corecfg.ProfilePortForward || in.Profile == corecfg.ProfileWireGuard || in.Profile == corecfg.ProfileTailscale {
			continue
		}
		if inboundReachProto(in) == "udp" {
			continue
		}
		out = append(out, in)
	}
	return out
}

// probeScheduledNode probes one node inbound for a scheduler round and
// reports (tested, down). Offline bookkeeping matches the chain batch
// (recordOfflineSkips): the listen dial is panel-side, so when the
// node's instance is offline the dial could only fail after burning
// its 4s timeout — and the listener the agent manages is down with
// the instance anyway — so the scheduler records the down sample
// directly instead of dialing a dead host for every node on it. The
// node card then shows the failure instead of sitting sample-less.
// A node with no public address or an invalid port is a config gap,
// not a failure (same rule as reachNoAddr on chains): skipped, no
// sample recorded.
func (s *Server) probeScheduledNode(in *db.Inbound) (tested, down bool) {
	// Defensive mirror of the collectNodeJobs filters: disabled and
	// pure-UDP nodes (incl. WireGuard) never get a sample, not even
	// an offline down.
	if !in.Enabled || inboundReachProto(in) == "udp" {
		return false, false
	}
	if s.Hub == nil || !s.Hub.IsOnline(in.ServerID) {
		s.recordProbe(db.ProbeTargetNode, in.ID, 0, false, 0, nodeOfflineText)
		return true, true
	}
	res, err := s.probeInboundListen(in)
	if err != nil {
		return false, false
	}
	return true, !res.OK
}

// runProbeRound probes every collected chain and node with bounded
// per-batch concurrency, then logs one summary line. It never panics
// the scheduler loop.
func (s *Server) runProbeRound() {
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("server: probe round: recovered panic: %v", rec)
		}
	}()
	deadline := time.Now().Add(probeRoundTimeout)
	var wg sync.WaitGroup
	s.beginProbeBatch()
	defer s.flushProbeBatch()
	// One inbound snapshot for both batches (v0.11.0 #20).
	roundInbounds, lerr := db.ListInbounds(s.DB)
	if lerr != nil {
		log.Printf("server: probe round: list inbounds: %v", lerr)
	}

	// Chain batch.
	var chainsTested, hopsDown atomic.Int64
	chainSem := make(chan struct{}, probeChainConc)
	for _, job := range s.collectProbeJobsFrom(roundInbounds) {
		job := job
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case chainSem <- struct{}{}:
				defer func() { <-chainSem }()
			case <-s.stop:
				return
			}
			if time.Now().After(deadline) {
				return // round overran; skip the rest, next round retries
			}
			segs, err := s.runChainProbe(job.run)
			if err != nil {
				if !errors.Is(err, errProbeAborted) {
					log.Printf("server: probe round: %s %d: %v", job.targetType, job.targetID, err)
				}
				return
			}
			chainsTested.Add(1)
			down := 0
			for _, seg := range segs {
				if seg.Status == reachDown {
					down++
				}
			}
			down += s.recordOfflineSkips(job.targetType, job.targetID, segs)
			hopsDown.Add(int64(down))
		}()
	}

	// Node batch (separate semaphore, same round deadline).
	var nodesTested, nodesDown atomic.Int64
	nodeSem := make(chan struct{}, probeNodeConc)
	for _, in := range s.collectNodeJobsFrom(roundInbounds) {
		in := in
		wg.Add(1)
		go func() {
			defer wg.Done()
			select {
			case nodeSem <- struct{}{}:
				defer func() { <-nodeSem }()
			case <-s.stop:
				return
			}
			if time.Now().After(deadline) {
				return
			}
			tested, down := s.probeScheduledNode(in)
			if tested {
				nodesTested.Add(1)
			}
			if down {
				nodesDown.Add(1)
			}
		}()
	}

	wg.Wait()
	log.Printf("server: probe round: %d chains tested, %d hops down, %d nodes tested, %d nodes down",
		chainsTested.Load(), hopsDown.Load(), nodesTested.Load(), nodesDown.Load())
}

// runChainProbe runs one chain probe with a hard wait bound. The probe
// goroutine itself is bounded by the per-segment RPC timeouts inside
// fillReach and still records its samples when it lands; we only stop
// waiting so one stuck chain cannot stall the round.
func (s *Server) runChainProbe(run func() ([]reachSeg, error)) ([]reachSeg, error) {
	type result struct {
		segs []reachSeg
		err  error
	}
	ch := make(chan result, 1)
	go func() {
		segs, err := run()
		ch <- result{segs, err}
	}()
	timer := time.NewTimer(probeChainTimeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.segs, r.err
	case <-timer.C:
		return nil, errors.New("探测超时")
	case <-s.stop:
		return nil, errProbeAborted
	}
}

// recordOfflineSkips stores a down sample for each segment that was
// skipped solely because the previous hop's agent is offline, and
// returns how many were stored.
//
// Offline bookkeeping (scheduler rounds only): fillReach marks such
// segments skip+reachOffline and recordReach intentionally does not
// persist skips — for a MANUAL probe that is right, the admin is
// looking at the live result anyway. But when the entry (or previous
// hop) instance is offline the chain IS unusable, and the scheduler is
// what keeps the transit pages and the "chain broken" duty-desk rule
// honest between clicks, so a scheduled round must leave a down sample
// behind. Skips for other reasons (agent needs upgrading, no address,
// UDP) are NOT recorded: they say nothing about the chain being down
// and recording them would false-alarm.
func (s *Server) recordOfflineSkips(targetType string, targetID int64, segs []reachSeg) int {
	n := 0
	for _, seg := range segs {
		if seg.Status == reachSkip && seg.Error == reachOffline {
			s.recordProbe(targetType, targetID, seg.Index, false, 0, reachOffline)
			n++
		}
	}
	return n
}

// handleTransitStatus returns the latest recorded state of every hop
// of every transit target (db.LatestHopStates), for the transit pages
// to render per-hop status without running a probe first.
func (s *Server) handleTransitStatus(w http.ResponseWriter, r *http.Request) {
	states, err := db.LatestHopStates(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "读取失败")
		return
	}
	sort.Slice(states, func(i, j int) bool {
		if states[i].TargetType != states[j].TargetType {
			return states[i].TargetType < states[j].TargetType
		}
		if states[i].TargetID != states[j].TargetID {
			return states[i].TargetID < states[j].TargetID
		}
		return states[i].HopIndex < states[j].HopIndex
	})
	items := make([]map[string]any, 0, len(states))
	for _, hs := range states {
		items = append(items, map[string]any{
			"target_type": hs.TargetType,
			"target_id":   hs.TargetID,
			"hop_index":   hs.HopIndex,
			"ok":          hs.OK,
			"ts":          hs.TS,
			"err":         hs.Err,
			"latency_ms":  hs.LatencyMS,
		})
	}
	jsonOK(w, map[string]any{"items": items, "generated_at": time.Now().Unix()})
}

// handleNodeStatus returns the latest probe sample of every node
// target (db.LatestNodeStates) — the contract the node cards use for
// automatic latency/status: one item per node inbound that has any
// recorded sample, with the sample's ok / latency_ms / ts / err.
func (s *Server) handleNodeStatus(w http.ResponseWriter, r *http.Request) {
	states, err := db.LatestNodeStates(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "读取失败")
		return
	}
	sort.Slice(states, func(i, j int) bool { return states[i].TargetID < states[j].TargetID })
	items := make([]map[string]any, 0, len(states))
	for _, ns := range states {
		items = append(items, map[string]any{
			"target_id":  ns.TargetID,
			"ok":         ns.OK,
			"latency_ms": ns.LatencyMS,
			"ts":         ns.TS,
			"err":        ns.Err,
		})
	}
	jsonOK(w, map[string]any{"items": items, "generated_at": time.Now().Unix()})
}
