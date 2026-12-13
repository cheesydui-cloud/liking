package db

import "testing"

// TestServerUserCounts: user_count 口径 = 绑定了「包含该实例的套餐」的
// 非管理员用户去重计数（user_packages.user_id 唯一，一人至多一个套餐，
// 但同一实例可被多个套餐包含，各套餐的用户都要计入）。管理员不计；
// 没有任何套餐包含的实例不在结果里（调用方取 0）。
func TestServerUserCounts(t *testing.T) {
	d := useDB(t)
	s1 := useServer(t, d, "入口一")
	s2 := useServer(t, d, "入口二")
	s3 := useServer(t, d, "无人实例")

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
