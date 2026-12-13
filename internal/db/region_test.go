package db

import (
	"testing"
)

func TestRegionManualWinsOverAuto(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	srv, err := CreateServer(d, "s1", "8.8.8.8", "tok1")
	if err != nil {
		t.Fatal(err)
	}
	// Auto detection from the public_host IP literal.
	if err := RefreshServerRegionAuto(d, srv); err != nil {
		t.Fatal(err)
	}
	if srv.RegionAuto != "US" || srv.RegionEffective != "US" {
		t.Fatalf("auto: %+v, want region_auto=US effective=US", srv)
	}
	// Manual override wins and survives an auto refresh.
	srv.RegionManual = "JP"
	if err := UpdateServer(d, srv); err != nil {
		t.Fatal(err)
	}
	got, err := GetServer(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RegionManual != "JP" || got.RegionEffective != "JP" {
		t.Fatalf("manual: %+v, want manual=JP effective=JP", got)
	}
	if err := RefreshServerRegionAuto(d, got); err != nil {
		t.Fatal(err)
	}
	if got.RegionManual != "JP" || got.RegionEffective != "JP" || got.RegionAuto != "US" {
		t.Fatalf("after refresh: %+v, want manual=JP auto=US effective=JP", got)
	}
	// Clearing the manual code falls back to auto.
	got.RegionManual = ""
	if err := UpdateServer(d, got); err != nil {
		t.Fatal(err)
	}
	again, err := GetServer(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if again.RegionEffective != "US" {
		t.Fatalf("cleared manual: effective=%q, want US", again.RegionEffective)
	}
}

func TestRegionAutoFromConnectIPOnOnline(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	srv, err := CreateServer(d, "s2", "example.invalid", "tok2")
	if err != nil {
		t.Fatal(err)
	}
	// Hostname public_host cannot be resolved offline; region stays empty.
	if err := RefreshServerRegionAuto(d, srv); err != nil {
		t.Fatal(err)
	}
	if srv.RegionAuto != "" {
		t.Fatalf("hostname host: region_auto=%q, want empty", srv.RegionAuto)
	}
	// Agent hello brings the real connect IP; MarkServerOnline re-detects.
	if err := MarkServerOnline(d, srv.ID, "v", "linux", "amd64", "223.5.5.5", nil); err != nil {
		t.Fatal(err)
	}
	got, err := GetServer(d, srv.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got.RegionAuto != "CN" || got.RegionEffective != "CN" {
		t.Fatalf("after online: %+v, want region_auto=CN", got)
	}
	// A private connect IP yields no region.
	srv2, err := CreateServer(d, "s3", "", "tok3")
	if err != nil {
		t.Fatal(err)
	}
	if err := MarkServerOnline(d, srv2.ID, "v", "linux", "amd64", "192.168.1.10", nil); err != nil {
		t.Fatal(err)
	}
	got2, err := GetServer(d, srv2.ID)
	if err != nil {
		t.Fatal(err)
	}
	if got2.RegionAuto != "" {
		t.Fatalf("private connect ip: region_auto=%q, want empty", got2.RegionAuto)
	}
}

func TestTrafficDailyGroupingAndLastActive(t *testing.T) {
	d, err := Open(":memory:")
	if err != nil {
		t.Fatal(err)
	}
	defer d.Close()
	srv, err := CreateServer(d, "s4", "", "tok4")
	if err != nil {
		t.Fatal(err)
	}
	var inboundID int64
	err = d.QueryRow(`INSERT INTO inbounds(server_id,name,profile,protocol,network,security,core,port,created_at)
		VALUES(?,?,?,?,?,?,?,?,?) RETURNING id`,
		srv.ID, "n1", "p", "vless", "tcp", "tls", "xray", 443, now()).Scan(&inboundID)
	if err != nil {
		t.Fatal(err)
	}
	u, err := CreateUser(d, "u1", "hash", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	items := []TrafficWrite{{UserID: u.ID, InboundID: inboundID, BilledUp: 10, BilledDown: 20, RawUp: 10, RawDown: 20}}
	if err := AddTrafficBatch(d, "2026-12-10", items); err != nil {
		t.Fatal(err)
	}
	if err := AddTrafficBatch(d, "2026-12-12", items); err != nil {
		t.Fatal(err)
	}

	byServer, err := TrafficDailyByServer(d, "2026-12-07", "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	pts := byServer[srv.ID]
	if len(pts) != 2 || pts[0].Day != "2026-12-10" || pts[0].Up != 10 || pts[1].Day != "2026-12-12" {
		t.Fatalf("byServer = %+v", pts)
	}
	byInbound, err := TrafficDailyByInbound(d, "2026-12-07", "2026-12-13")
	if err != nil {
		t.Fatal(err)
	}
	if len(byInbound[inboundID]) != 2 {
		t.Fatalf("byInbound = %+v", byInbound)
	}
	filled := FillTrafficDays("2026-12-07", "2026-12-13", pts)
	if len(filled) != 7 || filled[3].Day != "2026-12-10" || filled[0].Up != 0 {
		t.Fatalf("filled = %+v", filled)
	}

	last, err := UserLastActiveDays(d)
	if err != nil {
		t.Fatal(err)
	}
	if last[u.ID] != "2026-12-12" {
		t.Fatalf("lastActive = %v, want u -> 2026-12-12", last)
	}
	u2, err := CreateUser(d, "u2", "hash", "user", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, ok := last[u2.ID]; ok {
		t.Fatal("user without traffic must be absent from last-active map")
	}
}
