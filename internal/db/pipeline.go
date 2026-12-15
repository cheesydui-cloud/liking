package db

import (
	"database/sql"
	"sort"
	"strconv"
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

	// v0.11.0 #5: traffic_daily keeps 13 months of daily detail; older
	// months are folded into traffic_monthly before deletion so lifetime
	// totals stay exact. The audit log keeps the same 13-month window.
	trafficDetailMonths = 13
	metricsRetention    = 14 * 24 * time.Hour // per-minute server metrics (v0.11.0 #16: 30d -> 14d halves steady-state rows)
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

// InsertProbeResults appends a whole round of probe rows in ONE
// transaction (v0.11.0 #20). The scheduler used to autocommit every
// sample (60–100 single writes per round); semantics per row match
// InsertProbeResult exactly, and the batch is best-effort like the
// single-row path.
func InsertProbeResults(d *sql.DB, samples []ProbeSample) error {
	if d == nil || len(samples) == 0 {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	stmt, err := tx.Prepare(`INSERT INTO probe_results(target_type, target_id, hop_index, ts, ok, latency_ms, err)
		VALUES(?, ?, ?, ?, ?, ?, ?)`)
	if err != nil {
		return err
	}
	defer stmt.Close()
	now := time.Now().Unix()
	for _, smp := range samples {
		if smp.TargetType == "" || smp.TargetID == 0 {
			continue
		}
		ts := smp.TS
		if ts == 0 {
			ts = now
		}
		ok := 0
		if smp.OK {
			ok = 1
		}
		if _, err := stmt.Exec(smp.TargetType, smp.TargetID, smp.HopIndex, ts, ok, smp.LatencyMS, smp.Err); err != nil {
			return err
		}
	}
	return tx.Commit()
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
	// LatencyMS is the recorded per-hop dial latency (v0.12.0: the
	// personal-transit topology view renders it per segment; it was
	// always stored, LatestHopStates just never selected it).
	LatencyMS int64
}

func LatestHopStates(d *sql.DB) ([]HopState, error) {
	rows, err := d.Query(`SELECT p.target_type, p.target_id, p.hop_index, p.ok, p.ts, p.err, p.latency_ms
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
		if err := rows.Scan(&hs.TargetType, &hs.TargetID, &hs.HopIndex, &ok, &hs.TS, &hs.Err, &hs.LatencyMS); err != nil {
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

// ServerMetricsDownsampled (v0.11.0 #13) aggregates minute rows into
// at most maxPoints time buckets in SQL instead of loading the whole
// window into memory. Bucket values are averages over the bucket's
// minutes (NULLs ignored, matching how the old sample-picking
// downsample read on sparse data); up/down rates are averaged too.
// Bucket width is a whole number of minutes, at least one.
func ServerMetricsDownsampled(d *sql.DB, serverID int64, since int64, maxPoints int) ([]ServerMetric, error) {
	if maxPoints <= 0 {
		maxPoints = 160
	}
	now := time.Now().Unix()
	windowMin := int((now - since) / 60)
	if windowMin < 1 {
		windowMin = 1
	}
	bucketMin := (windowMin + maxPoints - 1) / maxPoints
	if bucketMin < 1 {
		bucketMin = 1
	}
	bucketSec := int64(bucketMin) * 60
	rows, err := d.Query(`SELECT (ts_min / ?) * ? AS bucket,
		AVG(cpu_pct), AVG(mem_pct), AVG(load1),
		CAST(AVG(up_bps) AS INTEGER), CAST(AVG(down_bps) AS INTEGER)
		FROM server_metrics_min WHERE server_id = ? AND ts_min >= ?
		GROUP BY bucket ORDER BY bucket`, bucketSec, bucketSec, serverID, since)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []ServerMetric
	for rows.Next() {
		var m ServerMetric
		var cpu, mem, load sql.NullFloat64
		m.ServerID = serverID
		if err := rows.Scan(&m.TSMin, &cpu, &mem, &load, &m.UpBps, &m.DownBps); err != nil {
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

// pipelineStateGet reads one bookkeeping value; absent keys read as 0.
func pipelineStateGet(d *sql.DB, key string) int64 {
	var v int64
	_ = d.QueryRow(`SELECT value FROM pipeline_state WHERE key = ?`, key).Scan(&v)
	return v
}

func pipelineStateSet(d *sql.DB, key string, v int64) {
	_, _ = d.Exec(`INSERT INTO pipeline_state(key, value) VALUES(?, ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, v)
}

// CleanupPipeline rolls up completed probe hours and enforces the
// retention windows. Safe to call repeatedly; intended to run at
// startup and on the existing daily backup loop, not in a new hot loop.
//
// v0.11.0 #7: the rollup is watermark-driven. The previous version
// re-rolled every completed hour present in the raw table on every
// run (~168 full recomputes/hour). Now only hours newer than the
// stored watermark are rolled, plus the single most recent completed
// hour as an overlap for late-arriving rows; the watermark advances
// only after every candidate hour rolled successfully, so a failed
// run simply retries the same hours next time. The first run after
// upgrade (no watermark) falls back to the legacy full enumeration
// once and seeds the watermark.
func CleanupPipeline(d *sql.DB) error {
	now := time.Now()
	curHour := hourStart(now.Unix())
	watermark := pipelineStateGet(d, "probe_rollup_through")
	var hours []int64
	if watermark == 0 {
		rows, err := d.Query(`SELECT DISTINCT (ts - ts % 3600) AS h FROM probe_results WHERE ts < ?`, curHour)
		if err != nil {
			return err
		}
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
	} else {
		rows, err := d.Query(`SELECT DISTINCT (ts - ts % 3600) AS h FROM probe_results
			WHERE ts < ? AND (ts - ts % 3600) > ? ORDER BY h`, curHour, watermark-3600)
		if err != nil {
			return err
		}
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
	}
	for _, h := range hours {
		if err := RollupProbeHour(d, h); err != nil {
			return err
		}
	}
	if target := curHour - 3600; target > watermark {
		pipelineStateSet(d, "probe_rollup_through", target)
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
	if err := pruneTrafficDaily(d, now); err != nil {
		return err
	}
	return pruneAudit(d, now)
}

// pruneTrafficDaily (v0.11.0 #5) folds every traffic_daily month older
// than the detail window into traffic_monthly, then deletes the daily
// rows, in one transaction: a crash can duplicate neither (the fold is
// an upsert keyed by (user, inbound, month) and only runs for months
// still present in the daily table). The first run that actually
// deletes rows leaves a trace in the audit log.
func pruneTrafficDaily(d *sql.DB, now time.Time) error {
	// Keep the current month plus the previous (trafficDetailMonths-1)
	// months as daily detail; anything strictly older is rolled up.
	cutoffMonth := now.AddDate(0, -(trafficDetailMonths - 1), 0).Format("2006-01")
	var pending int64
	if err := d.QueryRow(`SELECT COUNT(*) FROM traffic_daily WHERE substr(day, 1, 7) < ?`, cutoffMonth).Scan(&pending); err != nil {
		return err
	}
	if pending == 0 {
		return nil
	}
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO traffic_monthly(user_id, inbound_id, month, up, down)
		SELECT user_id, inbound_id, substr(day, 1, 7), SUM(up), SUM(down)
		FROM traffic_daily WHERE substr(day, 1, 7) < ?
		GROUP BY user_id, inbound_id, substr(day, 1, 7)
		ON CONFLICT(user_id, inbound_id, month) DO UPDATE SET
		  up = traffic_monthly.up + excluded.up,
		  down = traffic_monthly.down + excluded.down`, cutoffMonth); err != nil {
		return err
	}
	res, err := tx.Exec(`DELETE FROM traffic_daily WHERE substr(day, 1, 7) < ?`, cutoffMonth)
	if err != nil {
		return err
	}
	deleted, _ := res.RowsAffected()
	if _, err := tx.Exec(`INSERT INTO pipeline_state(key, value) VALUES('traffic_pruned_rows', ?)
		ON CONFLICT(key) DO UPDATE SET value = pipeline_state.value + excluded.value`, deleted); err != nil {
		return err
	}
	if _, err := tx.Exec(`INSERT INTO pipeline_state(key, value) VALUES('traffic_pruned_at', ?)
		ON CONFLICT(key) DO UPDATE SET value = excluded.value`, now.Unix()); err != nil {
		return err
	}
	if err := tx.Commit(); err != nil {
		return err
	}
	if deleted > 0 {
		_, _ = d.Exec(`INSERT INTO audit(at, user_id, action, detail) VALUES(?, 0, 'traffic_retention_prune', ?)`,
			now.Unix(), "traffic_daily: folded months before "+cutoffMonth+" into traffic_monthly, deleted "+itoa(deleted)+" daily rows")
	}
	return nil
}

// pruneAudit (v0.11.0 #5) drops audit rows older than the same
// 13-month window the traffic detail keeps. The audit table feeds only
// the recent-activity list, never an aggregate, so no rollup is kept.
func pruneAudit(d *sql.DB, now time.Time) error {
	cutoff := now.AddDate(0, -trafficDetailMonths, 0).Unix()
	res, err := d.Exec(`DELETE FROM audit WHERE at < ?`, cutoff)
	if err != nil {
		return err
	}
	if n, _ := res.RowsAffected(); n > 0 {
		pipelineStateSet(d, "audit_pruned_at", now.Unix())
		_, _ = d.Exec(`INSERT INTO pipeline_state(key, value) VALUES('audit_pruned_rows', ?)
			ON CONFLICT(key) DO UPDATE SET value = pipeline_state.value + excluded.value`, n)
	}
	return nil
}

func itoa(v int64) string {
	return strconv.FormatInt(v, 10)
}
