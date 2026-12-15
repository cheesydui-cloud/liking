package db

import (
	"database/sql"
	"fmt"
)

func CreatePackage(d *sql.DB, name string, trafficBytes int64, cycleDays, resetDay int, direction string) (*Package, error) {
	if direction == "" {
		direction = "oneway"
	}
	if cycleDays < 0 {
		cycleDays = 0
	}
	res, err := d.Exec(`INSERT INTO packages(name,traffic_bytes,cycle_days,reset_day,direction,created_at) VALUES(?,?,?,?,?,?)`,
		name, trafficBytes, cycleDays, resetDay, direction, now())
	if err != nil {
		return nil, err
	}
	id, _ := res.LastInsertId()
	return GetPackage(d, id)
}

const (
	PackageRelationsNone    = ""
	PackageRelationsInbound = "inbounds"
	PackageRelationsServer  = "servers"
)

func insertPackageTx(tx *sql.Tx, p *Package) (int64, error) {
	direction := p.Direction
	if direction == "" {
		direction = "oneway"
	}
	cycleDays := p.CycleDays
	if cycleDays < 0 {
		cycleDays = 0
	}
	mode, err := NormalizeResetMode(p.ResetMode)
	if err != nil {
		return 0, err
	}
	res, err := tx.Exec(`INSERT INTO packages(
		name,traffic_bytes,cycle_days,reset_day,direction,created_at,speed_limit,
		sub_rule_preset,sub_rule_categories,site_deny_categories,site_deny_domains,site_filter_mode,reset_mode,leak_protect,remark,price_cents,user_guide
	) VALUES(?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?,?)`, p.Name, p.TrafficBytes, cycleDays, p.ResetDay, direction, now(), p.SpeedLimit,
		p.SubRulePreset, encodeStringSlice(p.SubRuleCategories), encodeStringSlice(p.SiteDenyCategories), encodeStringSlice(p.SiteDenyDomains), p.SiteFilterMode, mode, boolInt(p.LeakProtect), p.Remark, p.PriceCents, p.UserGuide)
	if err != nil {
		return 0, err
	}
	return res.LastInsertId()
}

func updatePackageTx(tx *sql.Tx, p *Package) error {
	mode, err := NormalizeResetMode(p.ResetMode)
	if err != nil {
		return err
	}
	_, err = tx.Exec(`UPDATE packages SET name=?, traffic_bytes=?, cycle_days=?, reset_day=?, direction=?, speed_limit=?, sub_rule_preset=?, sub_rule_categories=?, site_deny_categories=?, site_deny_domains=?, site_filter_mode=?, reset_mode=?, leak_protect=?, remark=?, price_cents=?, user_guide=? WHERE id=?`,
		p.Name, p.TrafficBytes, p.CycleDays, p.ResetDay, p.Direction, p.SpeedLimit, p.SubRulePreset, encodeStringSlice(p.SubRuleCategories), encodeStringSlice(p.SiteDenyCategories), encodeStringSlice(p.SiteDenyDomains), p.SiteFilterMode, mode, boolInt(p.LeakProtect), p.Remark, p.PriceCents, p.UserGuide, p.ID)
	return err
}

func setPackageInboundsTx(tx *sql.Tx, pkgID int64, inboundIDs []int64, multipliers []float64, transitIDs []int64) error {
	if _, err := tx.Exec(`DELETE FROM package_inbounds WHERE package_id=?`, pkgID); err != nil {
		return err
	}
	transit := map[int64]struct{}{}
	for _, id := range transitIDs {
		if id > 0 {
			transit[id] = struct{}{}
		}
	}
	for i, iid := range inboundIDs {
		m := 1.0
		if i < len(multipliers) {
			got, err := normalizeMultiplier(multipliers[i])
			if err != nil {
				return err
			}
			m = got
		}
		flag := 0
		if _, ok := transit[iid]; ok {
			flag = 1
		}
		if _, err := tx.Exec(`INSERT INTO package_inbounds(package_id,inbound_id,multiplier,transit) VALUES(?,?,?,?)`, pkgID, iid, m, flag); err != nil {
			return err
		}
	}
	return nil
}

func setPackageServersTx(tx *sql.Tx, pkgID int64, serverIDs []int64) error {
	if _, err := tx.Exec(`DELETE FROM package_servers WHERE package_id=?`, pkgID); err != nil {
		return err
	}
	seen := map[int64]struct{}{}
	for _, sid := range serverIDs {
		if sid == 0 {
			continue
		}
		if _, ok := seen[sid]; ok {
			continue
		}
		seen[sid] = struct{}{}
		if _, err := tx.Exec(`INSERT INTO package_servers(package_id,server_id,multiplier) VALUES(?,?,1)`, pkgID, sid); err != nil {
			return err
		}
	}
	return nil
}

func CreatePackageConfigured(d *sql.DB, p *Package, relation string, ids []int64, multipliers []float64, transitIDs []int64) (*Package, error) {
	tx, err := d.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()
	id, err := insertPackageTx(tx, p)
	if err != nil {
		return nil, err
	}
	switch relation {
	case PackageRelationsInbound:
		if err := setPackageInboundsTx(tx, id, ids, multipliers, transitIDs); err != nil {
			return nil, err
		}
		if err := setPackageServersTx(tx, id, nil); err != nil {
			return nil, err
		}
	case PackageRelationsServer:
		if err := setPackageServersTx(tx, id, ids); err != nil {
			return nil, err
		}
		if err := setPackageInboundsTx(tx, id, nil, nil, nil); err != nil {
			return nil, err
		}
	default:
		return nil, fmt.Errorf("节点绑定模式无效")
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return GetPackage(d, id)
}

func UpdatePackageConfigured(d *sql.DB, p *Package, relation string, ids []int64, multipliers []float64, transitIDs []int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := updatePackageTx(tx, p); err != nil {
		return err
	}
	switch relation {
	case PackageRelationsNone:
	case PackageRelationsInbound:
		if err := setPackageInboundsTx(tx, p.ID, ids, multipliers, transitIDs); err != nil {
			return err
		}
		if err := setPackageServersTx(tx, p.ID, nil); err != nil {
			return err
		}
	case PackageRelationsServer:
		if err := setPackageServersTx(tx, p.ID, ids); err != nil {
			return err
		}
		if err := setPackageInboundsTx(tx, p.ID, nil, nil, nil); err != nil {
			return err
		}
	default:
		return fmt.Errorf("节点绑定模式无效")
	}
	return tx.Commit()
}

func GetPackage(d *sql.DB, id int64) (*Package, error) {
	p := &Package{}
	var catsRaw, denyCatsRaw, denyDomsRaw string
	var leak int
	err := d.QueryRow(`SELECT id,name,traffic_bytes,cycle_days,reset_day,direction,created_at,speed_limit,sub_rule_preset,sub_rule_categories,site_deny_categories,site_deny_domains,site_filter_mode,reset_mode,leak_protect,remark,price_cents,user_guide FROM packages WHERE id=?`, id).
		Scan(&p.ID, &p.Name, &p.TrafficBytes, &p.CycleDays, &p.ResetDay, &p.Direction, &p.CreatedAt, &p.SpeedLimit, &p.SubRulePreset, &catsRaw, &denyCatsRaw, &denyDomsRaw, &p.SiteFilterMode, &p.ResetMode, &leak, &p.Remark, &p.PriceCents, &p.UserGuide)
	if err != nil {
		return nil, err
	}
	p.LeakProtect = leak != 0
	p.SubRuleCategories = decodeStringSlice(catsRaw)
	p.SiteDenyCategories = decodeStringSlice(denyCatsRaw)
	p.SiteDenyDomains = decodeStringSlice(denyDomsRaw)
	rows, err := d.Query(`SELECT inbound_id, multiplier, transit FROM package_inbounds WHERE package_id=?`, id)
	if err != nil {
		return nil, err
	}
	for rows.Next() {
		var iid int64
		var m float64
		var transit int
		if err := rows.Scan(&iid, &m, &transit); err != nil {
			rows.Close()
			return nil, err
		}
		p.InboundIDs = append(p.InboundIDs, iid)
		p.Multipliers = append(p.Multipliers, m)
		if transit != 0 {
			p.TransitIDs = append(p.TransitIDs, iid)
		}
	}
	err = rows.Err()
	rows.Close()
	if err != nil {
		return nil, err
	}
	srows, err := d.Query(`SELECT server_id FROM package_servers WHERE package_id=? ORDER BY server_id`, id)
	if err != nil {
		return nil, err
	}
	defer srows.Close()
	p.ServerIDs = []int64{}
	for srows.Next() {
		var sid int64
		if err := srows.Scan(&sid); err != nil {
			return nil, err
		}
		p.ServerIDs = append(p.ServerIDs, sid)
	}
	if err := srows.Err(); err != nil {
		return nil, err
	}
	fids, err := PackageForwardIDs(d, id)
	if err != nil {
		return nil, err
	}
	if fids == nil {
		fids = []int64{}
	}
	p.ForwardIDs = fids
	return p, nil
}

func ListPackages(d *sql.DB) ([]*Package, error) {
	ids, err := queryIDs(d, `SELECT id FROM packages ORDER BY id`)
	if err != nil {
		return nil, err
	}
	byID, err := PackagesByIDs(d, ids)
	if err != nil {
		return nil, err
	}
	out := make([]*Package, 0, len(ids))
	for _, id := range ids {
		if pk := byID[id]; pk != nil {
			out = append(out, pk)
		}
	}
	return out, nil
}

// UserPackageGuide returns the name and user-visible guide of the package
// currently bound to a user ("" when unbound or the guide is empty). This
// is the single resolution path for every place the guide is delivered:
// the portal and the .conf header both read it live, so an admin edit is
// visible to existing users on their next refresh or export.
func UserPackageGuide(d *sql.DB, userID int64) (string, string, error) {
	var name, guide string
	err := d.QueryRow(`SELECT p.name, p.user_guide FROM user_packages up JOIN packages p ON p.id=up.package_id WHERE up.user_id=?`, userID).
		Scan(&name, &guide)
	if err == sql.ErrNoRows {
		return "", "", nil
	}
	if err != nil {
		return "", "", err
	}
	return name, guide, nil
}

func SetPackageInbounds(d *sql.DB, pkgID int64, inboundIDs []int64, multipliers []float64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setPackageInboundsTx(tx, pkgID, inboundIDs, multipliers, nil); err != nil {
		return err
	}
	return tx.Commit()
}

func SetPackageServers(d *sql.DB, pkgID int64, serverIDs []int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if err := setPackageServersTx(tx, pkgID, serverIDs); err != nil {
		return err
	}
	return tx.Commit()
}

func UpdatePackage(d *sql.DB, p *Package) error {
	mode, err := NormalizeResetMode(p.ResetMode)
	if err != nil {
		return err
	}
	_, err = d.Exec(`UPDATE packages SET name=?, traffic_bytes=?, cycle_days=?, reset_day=?, direction=?, speed_limit=?, sub_rule_preset=?, sub_rule_categories=?, site_deny_categories=?, site_deny_domains=?, site_filter_mode=?, reset_mode=?, leak_protect=?, remark=?, price_cents=?, user_guide=? WHERE id=?`,
		p.Name, p.TrafficBytes, p.CycleDays, p.ResetDay, p.Direction, p.SpeedLimit, p.SubRulePreset, encodeStringSlice(p.SubRuleCategories), encodeStringSlice(p.SiteDenyCategories), encodeStringSlice(p.SiteDenyDomains), p.SiteFilterMode, mode, boolInt(p.LeakProtect), p.Remark, p.PriceCents, p.UserGuide, p.ID)
	return err
}

// CopyPackagePolicy writes suite defaults onto a user. Call only on 开户 / 换套餐.
// LeakProtect is read from the package when the subscription is built, so it stays here.
func CopyPackagePolicy(dst *User, p *Package) {
	if dst == nil || p == nil {
		return
	}
	dst.SpeedLimit = p.SpeedLimit
	dst.SubRulePreset = p.SubRulePreset
	dst.SubRuleCategories = append([]string{}, p.SubRuleCategories...)
	dst.SiteFilterMode = p.SiteFilterMode
	dst.SiteDenyCategories = append([]string{}, p.SiteDenyCategories...)
	dst.SiteDenyDomains = append([]string{}, p.SiteDenyDomains...)
}

func DeletePackage(d *sql.DB, id int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`DELETE FROM package_forwards WHERE package_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM user_packages WHERE package_id=?`, id); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM packages WHERE id=?`, id); err != nil {
		return err
	}
	return tx.Commit()
}

// BindUserPackage swaps the package and resets the billing cycle as one
// transaction: a failure halfway must not leave the new package bound
// with the old cycle/usage still in place (BUG-04).
func BindUserPackage(d *sql.DB, userID, packageID, expiresAt int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`INSERT INTO user_packages(user_id,package_id,bound_at,expires_at) VALUES(?,?,?,?)
		ON CONFLICT(user_id) DO UPDATE SET package_id=excluded.package_id, bound_at=excluded.bound_at, expires_at=excluded.expires_at`,
		userID, packageID, now(), expiresAt); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE users SET cycle_start=?, used_up=0, used_down=0, expires_at=? WHERE id=?`, now(), expiresAt, userID); err != nil {
		return err
	}
	return tx.Commit()
}

// SetPackageExpiry updates expiry only. Does not reset traffic (unlike
// BindUserPackage). Both copies of the expiry (users + user_packages)
// move in one transaction: UserAccessOK reads both, so a half-applied
// update would leave the user blocked by the stale copy (BUG-03/04).
func SetPackageExpiry(d *sql.DB, userID, expiresAt int64) error {
	tx, err := d.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()
	if _, err := tx.Exec(`UPDATE users SET expires_at=? WHERE id=?`, expiresAt, userID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE user_packages SET expires_at=? WHERE user_id=?`, expiresAt, userID); err != nil {
		return err
	}
	return tx.Commit()
}

func UnbindUserPackage(d *sql.DB, userID int64) error {
	_, err := d.Exec(`DELETE FROM user_packages WHERE user_id=?`, userID)
	return err
}
