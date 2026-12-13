package server

import (
	"fmt"
	"net/http"
	"sort"
	"strconv"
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
	_ = db.InsertProbeResult(s.DB, db.ProbeSample{
		TargetType: targetType,
		TargetID:   targetID,
		HopIndex:   hopIndex,
		TS:         time.Now().Unix(),
		OK:         ok,
		LatencyMS:  latencyMS,
		Err:        errText,
	})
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
		rows, err := db.ServerMetrics(s.DB, srv.ID, since)
		if err != nil || len(rows) == 0 {
			continue
		}
		series[strconv.FormatInt(srv.ID, 10)] = downsampleMetrics(rows, maxMetricPoints)
	}
	jsonOK(w, map[string]any{"series": series})
}

func downsampleMetrics(rows []db.ServerMetric, max int) []db.ServerMetric {
	if len(rows) <= max || max <= 0 {
		return rows
	}
	step := (len(rows) + max - 1) / max
	out := make([]db.ServerMetric, 0, max+1)
	for i := 0; i < len(rows); i += step {
		out = append(out, rows[i])
	}
	if out[len(out)-1].TSMin != rows[len(rows)-1].TSMin {
		out = append(out, rows[len(rows)-1])
	}
	return out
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
	todoToNetworkNodes = "/network?section=nodes"
)

func (s *Server) probeTodos() []dashTodo {
	if s == nil || s.DB == nil {
		return nil
	}
	var out []dashTodo

	// P0: transit chain broken.
	if states, err := db.LatestHopStates(s.DB); err == nil {
		broken := map[string]int64{} // "type:id" -> id for name lookup
		types := map[string]string{}
		for _, hs := range states {
			if hs.OK {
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
				b.hit(s.probeTargetName(types[k], broken[k]))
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
			avg24, n24, err := db.ProbeLatencyAvg(s.DB, db.ProbeTargetNode, id, now-24*3600, now)
			if err != nil || n24 < latDegradeMinN {
				continue
			}
			base, nBase, err := db.ProbeLatencyAvg(s.DB, db.ProbeTargetNode, id, now-8*24*3600, now-24*3600)
			if err != nil || nBase < latDegradeMinN || base <= 0 {
				continue
			}
			if avg24 >= base*latDegradeFactor {
				name := ""
				if in, err := db.GetInbound(s.DB, id); err == nil && in != nil {
					name = in.Name
				}
				b.hit(name)
			}
		}
		if td, ok := b.todo(); ok {
			out = append(out, td)
		}
	}
	return out
}

func (s *Server) probeTargetName(targetType string, id int64) string {
	switch targetType {
	case db.ProbeTargetHopTraffic:
		if fw, err := db.GetTrafficForward(s.DB, id); err == nil && fw != nil {
			return fw.Name
		}
	case db.ProbeTargetHopInbound:
		if in, err := db.GetInbound(s.DB, id); err == nil && in != nil {
			return in.Name
		}
	}
	return ""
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
