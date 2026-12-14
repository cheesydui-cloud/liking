package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
	"strings"
	"time"

	"liking/internal/db"
)

// Stage-3 (v0.7.0) data-pipeline wiring: probe persistence, per-minute
// agent metrics, and the two probe-driven duty-desk rules. All storage
// is a side channel — probe behaviour/frequency and forwarding are
// untouched; recording is best-effort and never fails a request.

// recordProbe stores one probe outcome; errors are swallowed on purpose.
func (s *Server) recordProbe(targetType string, targetID int64, hopIndex int, ok bool, latencyMS int64, errText string) {
	if s == nil || s.DB == nil {
		return
	}
	smp := db.ProbeSample{
		TargetType: targetType,
		TargetID:   targetID,
		HopIndex:   hopIndex,
		TS:         time.Now().Unix(),
		OK:         ok,
		LatencyMS:  latencyMS,
		Err:        errText,
	}
	// v0.11.0 #20: during a scheduler round, samples buffer in memory
	// and flush as one transaction at round end (60–100 autocommit
	// writes become 1). Manual probes keep the immediate single-row
	// path — nothing about what is recorded changes, only when the
	// round's rows hit disk.
	s.probeBufMu.Lock()
	if s.probeBatch {
		s.probeBuf = append(s.probeBuf, smp)
		s.probeBufMu.Unlock()
		return
	}
	s.probeBufMu.Unlock()
	_ = db.InsertProbeResult(s.DB, smp)
}

// beginProbeBatch / flushProbeBatch bracket one scheduler round.
func (s *Server) beginProbeBatch() {
	s.probeBufMu.Lock()
	s.probeBatch = true
	s.probeBuf = s.probeBuf[:0]
	s.probeBufMu.Unlock()
}

func (s *Server) flushProbeBatch() {
	s.probeBufMu.Lock()
	batch := s.probeBuf
	s.probeBuf = nil
	s.probeBatch = false
	s.probeBufMu.Unlock()
	if len(batch) > 0 {
		_ = db.InsertProbeResults(s.DB, batch)
	}
}

// recordReach stores the measured segments of one hop-probe run.
// Segments that were not actually dialed (udp / skip) are not samples.
func (s *Server) recordReach(targetType string, targetID int64, segs []reachSeg) {
	for _, seg := range segs {
		switch seg.Status {
		case reachUp:
			s.recordProbe(targetType, targetID, seg.Index, true, seg.LatencyMS, "")
		case reachDown:
			s.recordProbe(targetType, targetID, seg.Index, false, 0, seg.Error)
		}
	}
}

// --- per-minute agent metrics -------------------------------------------

// noteServerMetric is the Hub.OnMetrics sink. It throttles to one write
// per server per minute (the db layer upserts within the minute anyway).
func (s *Server) noteServerMetric(serverID int64, cpuPct, memPct, load1 *float64, upBps, downBps int64) {
	if s == nil || s.DB == nil || serverID == 0 {
		return
	}
	min := time.Now().Unix() / 60
	s.metricsMu.Lock()
	if s.metricsMin == nil {
		s.metricsMin = map[int64]int64{}
	}
	if s.metricsMin[serverID] == min {
		s.metricsMu.Unlock()
		return
	}
	s.metricsMin[serverID] = min
	s.metricsMu.Unlock()
	_ = db.InsertServerMetric(s.DB, db.ServerMetric{
		ServerID: serverID,
		TSMin:    min * 60,
		CPUPct:   cpuPct,
		MemPct:   memPct,
		Load1:    load1,
		UpBps:    upBps,
		DownBps:  downBps,
	})
}

// --- read APIs ------------------------------------------------------------

func (s *Server) handleTransitAvailability(w http.ResponseWriter, r *http.Request) {
	items, err := db.ProbeAvailabilities(s.DB, 24)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "读取失败")
		return
	}
	out := make([]map[string]any, 0, len(items))
	for _, a := range items {
		out = append(out, map[string]any{
			"target_type":  a.TargetType,
			"target_id":    a.TargetID,
			"ok":           a.OK,
			"total":        a.Total,
			"avail_pct":    a.AvailPct,
			"avg_ms":       a.AvgMS,
			"window_hours": 24,
		})
	}
	jsonOK(w, map[string]any{"items": out})
}

// handleServersMetrics returns per-server minute series, downsampled to
// at most maxMetricPoints points per server so the payload stays small.
const maxMetricPoints = 160

func (s *Server) handleServersMetrics(w http.ResponseWriter, r *http.Request) {
	hours := 24
	if v := r.URL.Query().Get("hours"); v != "" {
		if n, err := strconv.Atoi(v); err == nil && n > 0 && n <= 24*7 {
			hours = n
		}
	}
	since := time.Now().Add(-time.Duration(hours) * time.Hour).Unix()
	servers, err := db.ListServers(s.DB)
	if err != nil {
		jsonErr(w, http.StatusInternalServerError, "读取失败")
		return
	}
	series := map[string][]db.ServerMetric{}
	for _, srv := range servers {
		if srv == nil {
			continue
		}
		rows, err := db.ServerMetricsDownsampled(s.DB, srv.ID, since, maxMetricPoints)
		if err != nil || len(rows) == 0 {
			continue
		}
		series[strconv.FormatInt(srv.ID, 10)] = rows
	}
	jsonOK(w, map[string]any{"series": series})
}

// --- probe-driven duty-desk rules ----------------------------------------
//
// Thresholds (documented per blueprint §4.3):
//   - transit_chain_down (P0): the LATEST recorded sample of any hop of a
//     chain is down → the chain counts once, however many hops are down.
//   - node_latency_degraded (P2): a node's mean successful latency over
//     the last 24h is >= 1.5x its mean over the previous 7 days
//     (24h..8d window), with at least 5 successful samples in each
//     window so thin data cannot trigger it.

const (
	latDegradeFactor   = 1.5
	latDegradeMinN     = 5
	todoToTransit      = "/forwards"
	todoToNetworkNodes = "/nodes"
)

// hopStateMaxAge bounds how old a hop's latest sample may be before the
// "chain broken" P0 stops trusting it (NEW-03). Since v0.9.0 the probe
// scheduler (probe_scheduler.go) re-tests chains every few minutes, so
// in practice the latest sample is fresh; the bound remains as a
// backstop for when automatic probing is disabled or the panel was
// down — a down sample from days ago says nothing about the chain now,
// and without a bound it stayed on the duty desk until the 7-day raw
// retention expired. 24h matches the other duty-desk windows.
const hopStateMaxAge = 24 * time.Hour

// probeTodosTTL is the O-N2 result cache lifetime. The dashboard polls
// every 5s and probeTodos runs a self-join over the 7-day raw probe
// table plus two latency queries per node; a ≤1 minute stale to-do
// list is acceptable for a duty desk.
const probeTodosTTL = 45 * time.Second

func (s *Server) probeTodos() []dashTodo {
	if s == nil || s.DB == nil {
		return nil
	}
	s.probeTodosMu.Lock()
	defer s.probeTodosMu.Unlock()
	if s.probeTodosCache != nil && time.Since(s.probeTodosAt) < probeTodosTTL {
		return s.probeTodosCache
	}
	out := s.probeTodosFresh()
	s.probeTodosCache = out
	s.probeTodosAt = time.Now()
	return out
}

func (s *Server) probeTodosFresh() []dashTodo {
	var out []dashTodo

	// P0: transit chain broken.
	if states, err := db.LatestHopStates(s.DB); err == nil {
		freshAfter := time.Now().Add(-hopStateMaxAge).Unix()
		broken := map[string]int64{} // "type:id" -> id for name lookup
		types := map[string]string{}
		for _, hs := range states {
			if hs.OK {
				continue
			}
			// NEW-03: a stale latest sample is not evidence about
			// the chain now, and a chain that no longer exists must
			// not alarm at all.
			if hs.TS < freshAfter {
				continue
			}
			if _, exists := s.probeTargetLookup(hs.TargetType, hs.TargetID); !exists {
				continue
			}
			k := fmt.Sprintf("%s:%d", hs.TargetType, hs.TargetID)
			broken[k] = hs.TargetID
			types[k] = hs.TargetType
		}
		if len(broken) > 0 {
			b := &todoBucket{key: "transit_chain_down", level: "p0", title: "中转链断", to: todoToTransit,
				textFmt: "%d 条中转链最新探测有跳不通"}
			keys := make([]string, 0, len(broken))
			for k := range broken {
				keys = append(keys, k)
			}
			sort.Strings(keys)
			for _, k := range keys {
				name, _ := s.probeTargetLookup(types[k], broken[k])
				b.hit(name, broken[k])
			}
			if td, ok := b.todo(); ok {
				out = append(out, td)
			}
		}
	}

	// P2: node latency degradation vs the previous-7-day baseline.
	if ids, err := db.ProbeTargets(s.DB, db.ProbeTargetNode); err == nil && len(ids) > 0 {
		now := time.Now().Unix()
		b := &todoBucket{key: "node_latency_degraded", level: "p2", title: "节点延迟劣化", to: todoToNetworkNodes,
			textFmt: "%d 个节点 24h 平均延迟较此前 7 天劣化 50%% 以上"}
		for _, id := range ids {
			// NEW-03: a deleted node keeps its probe history but
			// must not keep alarming.
			in, err := db.GetInbound(s.DB, id)
			if err != nil || in == nil {
				continue
			}
			avg24, n24, err := db.ProbeLatencyAvg(s.DB, db.ProbeTargetNode, id, now-24*3600, now)
			if err != nil || n24 < latDegradeMinN {
				continue
			}
			base, nBase, err := db.ProbeLatencyAvg(s.DB, db.ProbeTargetNode, id, now-8*24*3600, now-24*3600)
			if err != nil || nBase < latDegradeMinN || base <= 0 {
				continue
			}
			if avg24 >= base*latDegradeFactor {
				b.hit(in.Name, id)
			}
		}
		if td, ok := b.todo(); ok {
			// Land on the nodes page pre-filtered to exactly the
			// degraded nodes (bucket ids are uncapped, unlike names).
			parts := make([]string, len(b.ids))
			for i, id := range b.ids {
				parts[i] = strconv.FormatInt(id, 10)
			}
			td.To = todoToNetworkNodes + "?degraded=" + strings.Join(parts, ",")
			out = append(out, td)
		}
	}
	return out
}

// probeTargetLookup resolves a probe target to its display name and
// whether the target still exists.
func (s *Server) probeTargetLookup(targetType string, id int64) (string, bool) {
	switch targetType {
	case db.ProbeTargetHopTraffic:
		if fw, err := db.GetTrafficForward(s.DB, id); err == nil && fw != nil {
			return fw.Name, true
		}
	case db.ProbeTargetHopInbound:
		if in, err := db.GetInbound(s.DB, id); err == nil && in != nil {
			return in.Name, true
		}
	}
	return "", false
}

// mergeTodos appends probe-driven to-dos to the base list and re-sorts
// by level rank, then count.
func mergeTodos(base, extra []dashTodo) []dashTodo {
	out := append(append([]dashTodo{}, base...), extra...)
	sort.SliceStable(out, func(i, j int) bool {
		ri, rj := todoLevelRank(out[i].Level), todoLevelRank(out[j].Level)
		if ri != rj {
			return ri < rj
		}
		return out[i].Count > out[j].Count
	})
	return out
}
