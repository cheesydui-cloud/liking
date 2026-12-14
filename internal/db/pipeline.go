package db

import (
	"database/sql"
	"sort"
	"time"
)

// Stage-3 data pipeline storage (migration 0032). Everything here is a
// side channel: probes and agent metrics are recorded for history,
// availability and duty-desk rules; nothing in the forwarding or
// subscription path reads these tables.

const (
	ProbeTargetNode       = "node"
	ProbeTargetHopInbound = "hop_inbound"
	ProbeTargetHopTraffic = "hop_traffic"

	probeRawRetention    = 7 * 24 * time.Hour  // raw probe rows
	probeRollupRetention = 90 * 24 * time.Hour // hourly aggregates
	statsFrameRetention  = 72 * time.Hour      // T-01 stats frame dedupe records
	metricsRetention     = 30 * 24 * time.Hour // per-minute server metrics
)

// ProbeSample is one recorded probe outcome.
type ProbeSample struct {
	TargetType string `json:"target_type"`
	TargetID   int64  `json:"target_id"`
	HopIndex   int    `json:"hop_index"`
	TS         int64  `json:"ts"`
	OK         bool   `json:"ok"`
	LatencyMS  int64  `json:"latency_ms"`
	Err        string `json:"err,omitempty"`
}

// InsertProbeResult appends one raw probe row. Best-effort by design:
// callers ignore the error so a storage hiccup never fails a probe.
func InsertProbeResult(d *sql.DB, s ProbeSample) error {
	if d == nil || s.TargetType == "" || s.TargetID == 0 {
		return nil
	}
	if s.TS == 0 {
		s.TS = time.Now().Unix()
	}
	ok := 0
	if s.OK {
		ok = 1
	}
	_, err := d.Exec(`INSERT INTO probe_results(target_type, target_id, hop_index, ts, ok, latency_ms, err)
		VALUES(?, ?, ?, ?, ?, ?, ?)`, s.TargetType, s.TargetID, s.HopIndex, s.TS, ok, s.LatencyMS, s.Err)
	return err
}

// ProbeAvailability aggregates one target over the last windowHours,
// combining hourly rollups with raw rows newer than the last rollup.
// Hop targets aggregate across all hop indexes (a chain counts every
// hop sample). ok/total are sample counts, not chain-level verdicts.
type ProbeAvailability struct {
	TargetType string  `json:"target_type"`
	TargetID   int64   `json:"target_id"`
	OK         int64   `json:"ok"`
	Total      int64   `json:"total"`
	AvailPct   float64 `json:"avail_pct"`
	AvgMS      float64 `json:"avg_ms"`
}

// ProbeAvailabilities returns availability for every target that has
// any data (rollup or raw) inside the window.
func ProbeAvailabilities(d *sql.DB, windowHours int) ([]ProbeAvailability, error) {
	if windowHours <= 0 {
		windowHours = 24
	}
	since := time.Now().Add(-time.Duration(windowHours) * time.Hour).Unix()
	type key struct {
		typ string
		id  int64
	}
	acc := map[key]*ProbeAvailability{}
	var latSum map[key]float64 = map[key]float64{}
	var latN map[key]int64 = map[key]int64{}
	get := func(typ string, id int64) *ProbeAvailability {
		k := key{typ, id}
		a, ok := acc[k]
		if !ok {
			a = &ProbeAvailability{TargetType: typ, TargetID: id}
			acc[k] = a
		}
		return a
	}
	rows, err := d.Query(`SELECT target_type, target_id, ok_count, total, avg_ms
		FROM probe_rollup_hour WHERE hour >= ?`, since-3600)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var typ string
		var id, okc, tot int64
		var avg float64
		if err := rows.Scan(&typ, &id, &okc, &tot, &avg); err != nil {
			rows.Close()
			return nil, err
		}
		a := get(typ, id)
		a.OK += okc
		a.Total += tot
		k := key{typ, id}
		// The rollup avg_ms is the mean over SUCCESSFUL samples only
		// (RollupProbeHour averages the ok latencies), so it must be
		// weighted by ok_count, not total. Weighting by total inflated
		// the mean whenever an hour mixed many failures with a few
		// slow successes (NEW-02). The raw branch below already counts
		// successful samples only; both branches now share one basis.
		latSum[k] += avg * float64(okc)
		latN[k] += okc
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return nil, err
	}
	// Raw rows only from the current hour: completed hours are covered
	// by the rollup (CleanupPipeline runs at startup and on the hour),
	// so counting raw rows from earlier hours would double-count.
	rawSince := hourStart(time.Now().Unix())
	if rawSince < since {
		rawSince = since
	}
	rows2, err := d.Query(`SELECT target_type, target_id, ok, latency_ms FROM probe_results WHERE ts >= ?`, rawSince)
	if err != nil {
		return nil, err
	}
	defer rows2.Close()
	for rows2.Next() {
		var typ string
		var id, okv, lat int64
		if err := rows2.Scan(&typ, &id, &okv, &lat); err != nil {
			return nil, err
		}
		a := get(typ, id)
		a.Total++
		k := key{typ, id}
		if okv == 1 {
			a.OK++
			latSum[k] += float64(lat)
			latN[k]++
		}
	}
	if err := rows2.Err(); err != nil {
		return nil, err
	}
	out := make([]ProbeAvailability, 0, len(acc))
	for _, a := range acc {
		if a.Total == 0 {
			continue
		}
		a.AvailPct = float64(a.OK) * 100 / float64(a.Total)
		k := key{a.TargetType, a.TargetID}
		if latN[k] > 0 {
			a.AvgMS = latSum[k] / float64(latN[k])
		}
		out = append(out, *a)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].TargetType != out[j].TargetType {
			return out[i].TargetType < out[j].TargetType
		}
		return out[i].TargetID < out[j].TargetID
	})
	return out, nil
}

// ProbeLatencyAvg returns the mean latency of successful probes for one
// target in [from, to). n is the number of successful samples.
func ProbeLatencyAvg(d *sql.DB, targetType string, targetID int64, from, to int64) (avg float64, n int64, err error) {
	var sum sql.NullFloat64
	err = d.QueryRow(`SELECT AVG(latency_ms), COUNT(*) FROM probe_results
		WHERE target_type = ? AND target_id = ? AND ok = 1 AND ts >= ? AND ts < ?`,
		targetType, targetID, from, to).Scan(&sum, &n)
	if err != nil {
		return 0, 0, err
	}
	if sum.Valid {
		avg = sum.Float64
	}
	return avg, n, nil
}

// ProbeTargets lists distinct targets of one type that have any raw rows.
func ProbeTargets(d *sql.DB, targetType string) ([]int64, error) {
	rows, err := d.Query(`SELECT DISTINCT target_id FROM probe_results WHERE target_type = ? ORDER BY target_id`, targetType)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			return nil, err
		}
		out = append(out, id)
	}
	return out, rows.Err()
}

// LatestHopStates returns, per (target, hop_index), the most recent raw
// probe outcome for hop targets — the "chain broken" signal.
type HopState struct {
	TargetType string
	TargetID   int64
	HopIndex   int
	OK         bool
	TS         int64
	Err        string
}

func LatestHopStates(d *sql.DB) ([]HopState, error) {
	rows, err := d.Query(`SELECT p.target_type, p.target_id, p.hop_index, p.ok, p.ts, p.err
		FROM probe_results p
		JOIN (SELECT target_type, target_id, hop_index, MAX(ts) AS mts
		      FROM probe_results WHERE target_type IN (?, ?) GROUP BY target_type, target_id, hop_index) m
		  ON m.target_type = p.target_type AND m.target_id = p.target_id AND m.hop_index = p.hop_index AND m.mts = p.ts`,
		ProbeTargetHopInbound, ProbeTargetHopTraffic)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []HopState
	for rows.Next() {
		var hs HopState
		var ok int
		if err := rows.Scan(&hs.TargetType, &hs.TargetID, &hs.HopIndex, &ok, &hs.TS, &hs.Err); err != nil {
			return nil, err
		}
		hs.OK = ok == 1
		out = append(out, hs)
	}
	return out, rows.Err()
}

// NodeState is the most recent raw probe outcome for one node target
// (target_type = ProbeTargetNode, hop_index 0) — the "latest latency"
// signal the node cards render.
type NodeState struct {
	TargetID  int64
	OK        bool
	TS        int64
	LatencyMS int64
	Err       string
}

// LatestNodeStates returns, per node target, its most recent probe
// sample. "Most recent" is the last row inserted for the target (ts,
// then row id): a manual probe and a scheduler round can land in the
// same second, and the later write is the fresher fact.
func LatestNodeStates(d *sql.DB) ([]NodeState, error) {
	rows, err := d.Query(`SELECT p.target_id, p.ok, p.ts, p.latency_ms, p.err
		FROM probe_results p
		WHERE p.target_type = ?
		  AND p.id = (SELECT id FROM probe_results
		              WHERE target_type = ? AND target_id = p.target_id
		              ORDER BY ts DESC, id DESC LIMIT 1)`,
		ProbeTargetNode, ProbeTargetNode)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []NodeState
	for rows.Next() {
		var ns NodeState
		var ok int
		if err := rows.Scan(&ns.TargetID, &ok, &ns.TS, &ns.LatencyMS, &ns.Err); err != nil {
			return nil, err
		}
		ns.OK = ok == 1
		out = append(out, ns)
	}
	return out, rows.Err()
}

// ServerMetric is one per-minute agent-metrics row.
type ServerMetric struct {
	ServerID int64    `json:"server_id"`
	TSMin    int64    `json:"ts"`
	CPUPct   *float64 `json:"cpu_pct"`
	MemPct   *float64 `json:"mem_pct"`
	Load1    *float64 `json:"load1"`
	UpBps    int64    `json:"up_bps"`
	DownBps  int64    `json:"down_bps"`
}

// InsertServerMetric upserts the current minute's row for a server.
// Repeated heartbeats inside one minute refresh the same row.
func InsertServerMetric(d *sql.DB, m ServerMetric) error {
	if d == nil || m.ServerID == 0 {
		return nil
	}
	if m.TSMin == 0 {
		m.TSMin = time.Now().Unix()
	}
	m.TSMin -= m.TSMin % 60
	_, err := d.Exec(`INSERT INTO server_metrics_min(server_id, ts_min, cpu_pct, mem_pct, load1, up_bps, down_bps)
		VALUES(?, ?, ?, ?, ?, ?, ?)
		ON CONFLICT(server_id, ts_min) DO UPDATE SET cpu_pct = excluded.cpu_pct,
		  mem_pct = excluded.mem_pct, load1 = excluded.load1,
		  up_bps = excluded.up_bps, down_bps = excluded.down_bps`,
		m.ServerID, m.TSMin, nullF(m.CPUPct), nullF(m.MemPct), nullF(m.Load1), m.UpBps, m.DownBps)
	return err
}

func nullF(p *float64) sql.NullFloat64 {
	if p == nil {
		return sql.NullFloat64{}
	}
	return sql.NullFloat64{Float64: *p, Valid: true}
}

// ServerMetrics returns rows for one server since `since` (unix), oldest first.
func ServerMetrics(d *sql.DB, serverID int64, since int64) ([]ServerMetric, error) {
	rows, err := d.Query(`SELECT server_id, ts_min, cpu_pct, mem_pct, load1, up_bps, down_bps
		FROM server_metrics_min WHERE server_id = ? AND ts_min >= ? ORDER BY ts_min`, serverID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServerMetric
	for rows.Next() {
		var m ServerMetric
		var cpu, mem, load sql.NullFloat64
		if err := rows.Scan(&m.ServerID, &m.TSMin, &cpu, &mem, &load, &m.UpBps, &m.DownBps); err != nil {
			return nil, err
		}
		if cpu.Valid {
			v := cpu.Float64
			m.CPUPct = &v
		}
		if mem.Valid {
			v := mem.Float64
			m.MemPct = &v
		}
		if load.Valid {
			v := load.Float64
			m.Load1 = &v
		}
		out = append(out, m)
	}
	return out, rows.Err()
}

func hourStart(ts int64) int64 { return ts - ts%3600 }

// RollupProbeHour recomputes the hourly aggregate for one hour from raw
// rows and replaces the rollup row set for that hour. Idempotent.
func RollupProbeHour(d *sql.DB, hour int64) error {
	hour = hourStart(hour)
	rows, err := d.Query(`SELECT target_type, target_id, hop_index, ok, latency_ms
		FROM probe_results WHERE ts >= ? AND ts < ?`, hour, hour+3600)
	if err != nil {
		return err
	}
	type gk struct {
		typ string
		id  int64
		hop int
	}
	groups := map[gk][]int64{} // successful latencies
	totals := map[gk]int64{}
	oks := map[gk]int64{}
	for rows.Next() {
		var typ string
		var id, lat int64
		var hop, ok int
		if err := rows.Scan(&typ, &id, &hop, &ok, &lat); err != nil {
			rows.Close()
			return err
		}
		k := gk{typ, id, hop}
		totals[k]++
		if ok == 1 {
			oks[k]++
			groups[k] = append(groups[k], lat)
		}
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM probe_rollup_hour WHERE hour = ?`, hour); err != nil {
		return err
	}
	for k, tot := range totals {
		lats := groups[k]
		sort.Slice(lats, func(i, j int) bool { return lats[i] < lats[j] })
		var avg float64
		var p95 int64
		if len(lats) > 0 {
			var sum int64
			for _, v := range lats {
				sum += v
			}
			avg = float64(sum) / float64(len(lats))
			idx := (95*len(lats) + 99) / 100 // ceil(0.95*n), 1-based
			if idx < 1 {
				idx = 1
			}
			if idx > len(lats) {
				idx = len(lats)
			}
			p95 = lats[idx-1]
		}
		if _, err := tx.Exec(`INSERT INTO probe_rollup_hour(target_type, target_id, hop_index, hour, ok_count, total, avg_ms, p95_ms)
			VALUES(?, ?, ?, ?, ?, ?, ?, ?)`, k.typ, k.id, k.hop, hour, oks[k], tot, avg, p95); err != nil {
			return err
		}
	}
	return tx.Commit()
}

// CleanupPipeline rolls up every completed hour that still has raw rows
// and enforces the retention windows. Safe to call repeatedly; intended
// to run at startup and on the existing daily backup loop, not in a new
// hot loop.
func CleanupPipeline(d *sql.DB) error {
	now := time.Now()
	curHour := hourStart(now.Unix())
	// Roll up all complete hours present in raw data.
	rows, err := d.Query(`SELECT DISTINCT (ts - ts % 3600) AS h FROM probe_results WHERE ts < ?`, curHour)
	if err != nil {
		return err
	}
	var hours []int64
	for rows.Next() {
		var h int64
		if err := rows.Scan(&h); err != nil {
			rows.Close()
			return err
		}
		hours = append(hours, h)
	}
	rows.Close()
	if err := rows.Err(); err != nil {
		return err
	}
	for _, h := range hours {
		if err := RollupProbeHour(d, h); err != nil {
			return err
		}
	}
	if _, err := d.Exec(`DELETE FROM probe_results WHERE ts < ?`, now.Add(-probeRawRetention).Unix()); err != nil {
		return err
	}
	if _, err := d.Exec(`DELETE FROM probe_rollup_hour WHERE hour < ?`, now.Add(-probeRollupRetention).Unix()); err != nil {
		return err
	}
	if _, err := d.Exec(`DELETE FROM server_metrics_min WHERE ts_min < ?`, now.Add(-metricsRetention).Unix()); err != nil {
		return err
	}
	// T-01 frame records only need to outlive an agent's re-delivery
	// window (ack timeouts, reconnects, restarts) by a wide margin.
	if _, err := d.Exec(`DELETE FROM stats_frames WHERE created_at < ?`, now.Add(-statsFrameRetention).Unix()); err != nil {
		return err
	}
	return nil
}
