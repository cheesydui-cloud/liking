package db

import (
	"database/sql"
	"testing"
)

// TestServerUserCounts: user_count 口径 = 权益人数（见 ServerUserCounts
// 注释）。server 模式套餐经「实例上的平台入站」生效：套餐包含实例
// s1、s2，两台上各有平台入站时，套餐用户计入两台；同一实例可被多个
// 套餐包含，各套餐的用户都要计入。管理员不计；没有任何权益指向的
// 实例不在结果里（调用方取 0）。
func TestServerUserCounts(t *testing.T) {
	d := useDB(t)
	s1 := useServer(t, d, "入口一")
	s2 := useServer(t, d, "入口二")
	s3 := useServer(t, d, "无人实例")
	useNode(t, d, s1.ID, "节点一", 10001, "vless", `{}`)
	useNode(t, d, s2.ID, "节点二", 10002, "vless", `{}`)

	pkgA := usePackageServers(t, d, "套餐A", s1.ID, s2.ID)
	pkgB := usePackageServers(t, d, "套餐B", s1.ID)

	useCustomer(t, d, "alice", pkgA, 0)
	useCustomer(t, d, "bob", pkgB, 0)
	useCustomerRole(t, d, "root", "admin", pkgA, 0)

	counts, err := ServerUserCounts(d)
	if err != nil {
		t.Fatal(err)
	}
	if counts[s1.ID] != 2 {
		t.Fatalf("s1 user_count = %d, want 2 (alice via pkgA + bob via pkgB; admin excluded)", counts[s1.ID])
	}
	if counts[s2.ID] != 1 {
		t.Fatalf("s2 user_count = %d, want 1 (alice via pkgA only)", counts[s2.ID])
	}
	if _, ok := counts[s3.ID]; ok {
		t.Fatalf("s3 must be absent from counts, got %d", counts[s3.ID])
	}
}

// TestServerUserCountsInboundMode: 现网套餐全部是 inbound 模式（UI 只
// 提交 inbound_ids，package_servers 为空），人数必须经 package_inbounds
// 这条腿算出来——旧实现只有 package_servers 一条腿，线上必然全 0，
// 这组用例就是堵这个漏检的。
func TestServerUserCountsInboundMode(t *testing.T) {
	d := useDB(t)
	s1 := useServer(t, d, "入口一")
	s2 := useServer(t, d, "入口二")
	n1 := useNode(t, d, s1.ID, "节点一", 10011, "vless", `{}`)
	useNode(t, d, s2.ID, "节点二", 10012, "vless", `{}`)

	pkg := usePackageInbounds(t, d, "入站套餐", n1.ID)
	useCustomer(t, d, "carol", pkg, 0)
	useCustomer(t, d, "dave", pkg, 0)
	useCustomerRole(t, d, "root", "admin", pkg, 0)

	counts, err := ServerUserCounts(d)
	if err != nil {
		t.Fatal(err)
	}
	if counts[s1.ID] != 2 {
		t.Fatalf("s1 user_count = %d, want 2 (carol + dave via inbound-mode package; admin excluded)", counts[s1.ID])
	}
	if _, ok := counts[s2.ID]; ok {
		t.Fatalf("s2 must be absent from counts (its inbound is in no package), got %d", counts[s2.ID])
	}
}

// TestServerUserCountsOwnedInbounds: 用户自有入站（owner_user_id=该用户，
// 如自建中转落地）也算权益；与套餐腿命中同一实例时去重只计一次；
// 管理员自有入站不计管理员。
func TestServerUserCountsOwnedInbounds(t *testing.T) {
	d := useDB(t)
	s1 := useServer(t, d, "落地一")
	n1 := useNode(t, d, s1.ID, "平台节点", 10021, "vless", `{}`)
	pkg := usePackageInbounds(t, d, "入站套餐", n1.ID)

	erin := useCustomer(t, d, "erin", pkg, 0)   // 套餐腿 + 自有腿都命中 s1
	frank := useCustomer(t, d, "frank", nil, 0) // 无套餐，只有自有入站
	root := useCustomerRole(t, d, "root", "admin", nil, 0)
	useOwnedNode(t, d, s1.ID, erin.ID, "erin自建落地", 10022)
	useOwnedNode(t, d, s1.ID, frank.ID, "frank自建落地", 10023)
	useOwnedNode(t, d, s1.ID, root.ID, "root自建落地", 10024)

	counts, err := ServerUserCounts(d)
	if err != nil {
		t.Fatal(err)
	}
	if counts[s1.ID] != 2 {
		t.Fatalf("s1 user_count = %d, want 2 (erin counted once across both legs + frank via owned inbound; admin excluded)", counts[s1.ID])
	}
}

// TestBoundServerCustomersUnionCaliber: 删除保护的 boundServerCustomers
// 与 ServerUserCounts 同口径——inbound 模式套餐也要能报出客户数，
// 否则删实例时 inbound 模式套餐的用户会被漏报。
func TestBoundServerCustomersUnionCaliber(t *testing.T) {
	d := useDB(t)
	s1 := useServer(t, d, "入口一")
	n1 := useNode(t, d, s1.ID, "节点一", 10031, "vless", `{}`)

	pkgIn := usePackageInbounds(t, d, "入站套餐", n1.ID)
	useCustomer(t, d, "gina", pkgIn, 0)
	useCustomer(t, d, "henry", pkgIn, 0)
	pkgSrv := usePackageServers(t, d, "整机套餐", s1.ID)
	useCustomer(t, d, "ivan", pkgSrv, 0)

	name, n, err := boundServerCustomers(d, s1.ID)
	if err != nil {
		t.Fatal(err)
	}
	if name != "入站套餐" || n != 2 {
		t.Fatalf("boundServerCustomers = (%q, %d), want (%q, 2) — inbound-mode package has the most customers", name, n, "入站套餐")
	}
}

func useOwnedNode(t *testing.T, d *sql.DB, serverID, ownerID int64, name string, port int) *Inbound {
	t.Helper()
	in, err := CreateInbound(d, &Inbound{
		ServerID: serverID, Name: name, Profile: "vless",
		Protocol: "vless", Network: "tcp", Security: "none", Core: "xray",
		Listen: "0.0.0.0", Port: port, Enabled: true, Settings: "{}", LineKind: "direct",
		OwnerUserID: ownerID,
	})
	if err != nil {
		t.Fatal(err)
	}
	return in
}
