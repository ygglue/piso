package db

import (
	"crypto/rand"
	"database/sql"
	"encoding/hex"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"strings"
	"time"

	"golang.org/x/crypto/bcrypt"
	_ "modernc.org/sqlite"
)

var ErrNotFound = errors.New("record not found")

type Store struct {
	DB *sql.DB
}

func Open(path string) (*Store, error) {
	if path != ":memory:" {
		if err := os.MkdirAll(filepath.Dir(path), 0755); err != nil {
			return nil, fmt.Errorf("mkdir db dir: %w", err)
		}
	}
	sqlDB, err := sql.Open("sqlite", path)
	if err != nil {
		return nil, fmt.Errorf("open sqlite: %w", err)
	}
	// SQLite handles concurrent reads/writes cleanly with WAL and a single writer pool.
	sqlDB.SetMaxOpenConns(1)

	if _, err := sqlDB.Exec(`PRAGMA journal_mode=WAL; PRAGMA foreign_keys=ON; PRAGMA busy_timeout=5000;`); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("sqlite pragmas: %w", err)
	}

	s := &Store{DB: sqlDB}
	if err := s.migrate(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("migrate: %w", err)
	}
	if err := s.seedDefaults(); err != nil {
		_ = sqlDB.Close()
		return nil, fmt.Errorf("seed: %w", err)
	}
	return s, nil
}

func (s *Store) Close() error {
	return s.DB.Close()
}

func (s *Store) migrate() error {
	stmts := []string{
		`CREATE TABLE IF NOT EXISTS users (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			display_name TEXT NOT NULL DEFAULT '',
			device_token TEXT NOT NULL UNIQUE,
			fp_hash TEXT NOT NULL DEFAULT '',
			device_model TEXT NOT NULL DEFAULT '',
			dhcp_hostname TEXT NOT NULL DEFAULT '',
			remaining_seconds INTEGER NOT NULL DEFAULT 0,
			status TEXT NOT NULL DEFAULT 'idle',
			is_vip INTEGER NOT NULL DEFAULT 0,
			multi_device INTEGER NOT NULL DEFAULT 0,
			up_kbps INTEGER NOT NULL DEFAULT 0,
			down_kbps INTEGER NOT NULL DEFAULT 0,
			total_spent_php INTEGER NOT NULL DEFAULT 0,
			notes TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_seen_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_users_fp_hash ON users(fp_hash);`,
		`CREATE INDEX IF NOT EXISTS idx_users_status ON users(status);`,
		`CREATE TABLE IF NOT EXISTS device_bindings (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			mac_address TEXT NOT NULL UNIQUE,
			ip_address TEXT NOT NULL DEFAULT '',
			hostname TEXT NOT NULL DEFAULT '',
			is_randomized INTEGER NOT NULL DEFAULT 0,
			is_current INTEGER NOT NULL DEFAULT 1,
			first_seen_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP,
			last_seen_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_bindings_user_current ON device_bindings(user_id, is_current);`,
		`CREATE TABLE IF NOT EXISTS rates (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			amount_php INTEGER NOT NULL UNIQUE,
			duration_seconds INTEGER NOT NULL,
			label TEXT NOT NULL DEFAULT '',
			up_kbps INTEGER NOT NULL DEFAULT 0,
			down_kbps INTEGER NOT NULL DEFAULT 0,
			allow_pause INTEGER NOT NULL DEFAULT 1
		);`,
		`CREATE TABLE IF NOT EXISTS vouchers (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			code TEXT NOT NULL UNIQUE,
			duration_seconds INTEGER NOT NULL,
			up_kbps INTEGER NOT NULL DEFAULT 0,
			down_kbps INTEGER NOT NULL DEFAULT 0,
			redeemed_by_user_id INTEGER REFERENCES users(id) ON DELETE SET NULL,
			redeemed_at DATETIME,
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE TABLE IF NOT EXISTS subvendos (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			name TEXT NOT NULL,
			code TEXT NOT NULL UNIQUE,
			secret TEXT NOT NULL,
			location TEXT NOT NULL DEFAULT '',
			enabled INTEGER NOT NULL DEFAULT 1,
			last_ip TEXT NOT NULL DEFAULT '',
			last_seen_at DATETIME,
			firmware_version TEXT NOT NULL DEFAULT '',
			rssi INTEGER NOT NULL DEFAULT 0
		);`,
		`CREATE TABLE IF NOT EXISTS transactions (
			id INTEGER PRIMARY KEY AUTOINCREMENT,
			user_id INTEGER NOT NULL REFERENCES users(id) ON DELETE CASCADE,
			subvendo_id INTEGER REFERENCES subvendos(id) ON DELETE SET NULL,
			type TEXT NOT NULL,
			amount_php INTEGER NOT NULL DEFAULT 0,
			seconds_delta INTEGER NOT NULL DEFAULT 0,
			note TEXT NOT NULL DEFAULT '',
			created_at DATETIME NOT NULL DEFAULT CURRENT_TIMESTAMP
		);`,
		`CREATE INDEX IF NOT EXISTS idx_tx_created_at ON transactions(created_at);`,
		`CREATE TABLE IF NOT EXISTS settings (
			key TEXT PRIMARY KEY,
			value TEXT NOT NULL
		);`,
	}
	for _, stmt := range stmts {
		if _, err := s.DB.Exec(stmt); err != nil {
			return err
		}
	}
	return nil
}

func (s *Store) seedDefaults() error {
	var rateCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM rates`).Scan(&rateCount); err != nil {
		return err
	}
	if rateCount == 0 {
		defaults := []Rate{
			{AmountPHP: 1, DurationSeconds: 600, Label: "10 Mins", UpKbps: 5000, DownKbps: 15000, AllowPause: true},
			{AmountPHP: 5, DurationSeconds: 3600, Label: "1 Hour", UpKbps: 5000, DownKbps: 15000, AllowPause: true},
			{AmountPHP: 10, DurationSeconds: 10800, Label: "3 Hours", UpKbps: 8000, DownKbps: 25000, AllowPause: true},
			{AmountPHP: 20, DurationSeconds: 25200, Label: "7 Hours", UpKbps: 10000, DownKbps: 30000, AllowPause: true},
		}
		for _, r := range defaults {
			if _, err := s.DB.Exec(
				`INSERT INTO rates(amount_php, duration_seconds, label, up_kbps, down_kbps, allow_pause) VALUES(?, ?, ?, ?, ?, ?)`,
				r.AmountPHP, r.DurationSeconds, r.Label, r.UpKbps, r.DownKbps, boolToInt(r.AllowPause),
			); err != nil {
				return err
			}
		}
	}

	var vendoCount int
	if err := s.DB.QueryRow(`SELECT COUNT(*) FROM subvendos`).Scan(&vendoCount); err != nil {
		return err
	}
	if vendoCount == 0 {
		secret := RandomHex(16)
		if _, err := s.DB.Exec(
			`INSERT INTO subvendos(name, code, secret, location, enabled) VALUES(?, ?, ?, ?, 1)`,
			"Main Vendo", "vendo-1", secret, "Main Box",
		); err != nil {
			return err
		}
	}

	// Default settings
	defaultHash, err := bcrypt.GenerateFromPassword([]byte("admin123"), bcrypt.DefaultCost)
	if err != nil {
		return err
	}
	defaults := map[string]string{
		"admin_username":      "admin",
		"admin_password_hash": string(defaultHash),
		"portal_title":        "Piso WiFi",
		"portal_announcement": "",
		"allow_pause":         "true",
	}
	for k, v := range defaults {
		if _, err := s.DB.Exec(`INSERT OR IGNORE INTO settings(key, value) VALUES(?, ?)`, k, v); err != nil {
			return err
		}
	}
	return nil
}

func RandomHex(nBytes int) string {
	b := make([]byte, nBytes)
	if _, err := rand.Read(b); err != nil {
		return fmt.Sprintf("%d", time.Now().UnixNano())
	}
	return hex.EncodeToString(b)
}

func boolToInt(b bool) int {
	if b {
		return 1
	}
	return 0
}

func NormalizeMAC(mac string) string {
	return strings.ToLower(strings.TrimSpace(mac))
}

// --- Settings ---

func (s *Store) GetSetting(key string) (string, error) {
	var val string
	err := s.DB.QueryRow(`SELECT value FROM settings WHERE key = ?`, key).Scan(&val)
	if errors.Is(err, sql.ErrNoRows) {
		return "", ErrNotFound
	}
	return val, err
}

func (s *Store) SetSetting(key, val string) error {
	_, err := s.DB.Exec(`INSERT INTO settings(key, value) VALUES(?, ?) ON CONFLICT(key) DO UPDATE SET value = excluded.value`, key, val)
	return err
}

func (s *Store) GetAllSettings() (map[string]string, error) {
	rows, err := s.DB.Query(`SELECT key, value FROM settings`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	out := make(map[string]string)
	for rows.Next() {
		var k, v string
		if err := rows.Scan(&k, &v); err != nil {
			return nil, err
		}
		if k == "admin_password_hash" {
			continue
		}
		out[k] = v
	}
	return out, rows.Err()
}

// --- Users & Device Bindings ---

const userCols = `id, display_name, device_token, fp_hash, device_model, dhcp_hostname, remaining_seconds, status, is_vip, multi_device, up_kbps, down_kbps, total_spent_php, notes, created_at, last_seen_at`

func scanUser(scanner interface{ Scan(...any) error }) (*User, error) {
	var u User
	var vip, multi int
	err := scanner.Scan(
		&u.ID, &u.DisplayName, &u.DeviceToken, &u.FPHash, &u.DeviceModel, &u.DHCPHostname,
		&u.RemainingSeconds, &u.Status, &vip, &multi, &u.UpKbps, &u.DownKbps,
		&u.TotalSpentPHP, &u.Notes, &u.CreatedAt, &u.LastSeenAt,
	)
	if err != nil {
		if errors.Is(err, sql.ErrNoRows) {
			return nil, ErrNotFound
		}
		return nil, err
	}
	u.IsVIP = vip != 0
	u.MultiDevice = multi != 0
	return &u, nil
}

func (s *Store) CreateUser(u *User) error {
	if u.DeviceToken == "" {
		u.DeviceToken = RandomHex(16)
	}
	if u.Status == "" {
		u.Status = "idle"
	}
	now := time.Now().UTC()
	res, err := s.DB.Exec(
		`INSERT INTO users(display_name, device_token, fp_hash, device_model, dhcp_hostname, remaining_seconds, status, is_vip, multi_device, up_kbps, down_kbps, total_spent_php, notes, created_at, last_seen_at)
		 VALUES(?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?, ?)`,
		u.DisplayName, u.DeviceToken, u.FPHash, u.DeviceModel, u.DHCPHostname,
		u.RemainingSeconds, u.Status, boolToInt(u.IsVIP), boolToInt(u.MultiDevice),
		u.UpKbps, u.DownKbps, u.TotalSpentPHP, u.Notes, now, now,
	)
	if err != nil {
		return err
	}
	id, err := res.LastInsertId()
	if err != nil {
		return err
	}
	u.ID = id
	u.CreatedAt = now
	u.LastSeenAt = now
	return nil
}

func (s *Store) GetUserByID(id int64) (*User, error) {
	u, err := scanUser(s.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE id = ?`, id))
	if err != nil {
		return nil, err
	}
	_ = s.attachUserBindingSummary(u)
	return u, nil
}

func (s *Store) GetUserByToken(token string) (*User, error) {
	if token == "" {
		return nil, ErrNotFound
	}
	u, err := scanUser(s.DB.QueryRow(`SELECT `+userCols+` FROM users WHERE device_token = ?`, token))
	if err != nil {
		return nil, err
	}
	_ = s.attachUserBindingSummary(u)
	return u, nil
}

func (s *Store) GetUserByMAC(mac string) (*User, *DeviceBinding, error) {
	mac = NormalizeMAC(mac)
	if mac == "" {
		return nil, nil, ErrNotFound
	}
	b, err := s.GetBindingByMAC(mac)
	if err != nil {
		return nil, nil, err
	}
	u, err := s.GetUserByID(b.UserID)
	if err != nil {
		return nil, nil, err
	}
	return u, b, nil
}

func (s *Store) FindUsersByFPHash(fpHash string) ([]*User, error) {
	if fpHash == "" {
		return nil, nil
	}
	rows, err := s.DB.Query(`SELECT `+userCols+` FROM users WHERE fp_hash = ? ORDER BY last_seen_at DESC`, fpHash)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, u := range list {
		_ = s.attachUserBindingSummary(u)
	}
	return list, nil
}

func (s *Store) attachUserBindingSummary(u *User) error {
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM device_bindings WHERE user_id = ?`, u.ID).Scan(&u.MACCount)
	err := s.DB.QueryRow(
		`SELECT mac_address, ip_address FROM device_bindings WHERE user_id = ? AND is_current = 1 ORDER BY last_seen_at DESC LIMIT 1`,
		u.ID,
	).Scan(&u.CurrentMAC, &u.CurrentIP)
	if errors.Is(err, sql.ErrNoRows) {
		_ = s.DB.QueryRow(
			`SELECT mac_address, ip_address FROM device_bindings WHERE user_id = ? ORDER BY last_seen_at DESC LIMIT 1`,
			u.ID,
		).Scan(&u.CurrentMAC, &u.CurrentIP)
		return nil
	}
	return err
}

func (s *Store) ListUsers(query string) ([]*User, error) {
	var rows *sql.Rows
	var err error
	q := strings.TrimSpace(query)
	if q == "" {
		rows, err = s.DB.Query(`SELECT ` + userCols + ` FROM users ORDER BY CASE status WHEN 'active' THEN 0 WHEN 'paused' THEN 1 ELSE 2 END, last_seen_at DESC`)
	} else {
		like := "%" + q + "%"
		rows, err = s.DB.Query(
			`SELECT DISTINCT u.`+strings.ReplaceAll(userCols, ", ", ", u.")+` FROM users u
			 LEFT JOIN device_bindings b ON b.user_id = u.id
			 WHERE u.display_name LIKE ? OR u.device_model LIKE ? OR u.dhcp_hostname LIKE ? OR b.mac_address LIKE ? OR b.ip_address LIKE ?
			 ORDER BY u.last_seen_at DESC`,
			like, like, like, like, like,
		)
	}
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	for _, u := range list {
		_ = s.attachUserBindingSummary(u)
	}
	return list, nil
}

func (s *Store) ListAuthorizedUsers() ([]*User, error) {
	rows, err := s.DB.Query(`SELECT ` + userCols + ` FROM users WHERE status = 'active' OR is_vip = 1`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var list []*User
	for rows.Next() {
		u, err := scanUser(rows)
		if err != nil {
			return nil, err
		}
		list = append(list, u)
	}
	return list, rows.Err()
}

func (s *Store) UpdateUserMetadata(id int64, fpHash, deviceModel, dhcpHostname string) error {
	now := time.Now().UTC()
	_, err := s.DB.Exec(
		`UPDATE users SET
			fp_hash = CASE WHEN ? != '' THEN ? ELSE fp_hash END,
			device_model = CASE WHEN ? != '' THEN ? ELSE device_model END,
			dhcp_hostname = CASE WHEN ? != '' THEN ? ELSE dhcp_hostname END,
			last_seen_at = ?
		 WHERE id = ?`,
		fpHash, fpHash, deviceModel, deviceModel, dhcpHostname, dhcpHostname, now, id,
	)
	return err
}

func (s *Store) UpdateUserAdmin(id int64, displayName, notes string, isVIP, multiDevice bool, upKbps, downKbps int) error {
	_, err := s.DB.Exec(
		`UPDATE users SET display_name = ?, notes = ?, is_vip = ?, multi_device = ?, up_kbps = ?, down_kbps = ? WHERE id = ?`,
		displayName, notes, boolToInt(isVIP), boolToInt(multiDevice), upKbps, downKbps, id,
	)
	return err
}

func (s *Store) SetUserStatusAndTime(id int64, status string, remainingSeconds int) error {
	_, err := s.DB.Exec(`UPDATE users SET status = ?, remaining_seconds = ? WHERE id = ?`, status, remainingSeconds, id)
	return err
}

func (s *Store) AddUserSpentAndTime(id int64, addPesos, addSeconds int, status string) error {
	_, err := s.DB.Exec(
		`UPDATE users SET remaining_seconds = remaining_seconds + ?, total_spent_php = total_spent_php + ?, status = ?, last_seen_at = ? WHERE id = ?`,
		addSeconds, addPesos, status, time.Now().UTC(), id,
	)
	return err
}

func (s *Store) TickActiveUsers() ([]int64, error) {
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	if _, err := tx.Exec(`UPDATE users SET remaining_seconds = remaining_seconds - 1 WHERE status = 'active' AND is_vip = 0 AND remaining_seconds > 0`); err != nil {
		return nil, err
	}
	rows, err := tx.Query(`SELECT id FROM users WHERE status = 'active' AND is_vip = 0 AND remaining_seconds <= 0`)
	if err != nil {
		return nil, err
	}
	var expired []int64
	for rows.Next() {
		var id int64
		if err := rows.Scan(&id); err != nil {
			rows.Close()
			return nil, err
		}
		expired = append(expired, id)
	}
	rows.Close()

	if len(expired) > 0 {
		if _, err := tx.Exec(`UPDATE users SET status = 'idle', remaining_seconds = 0 WHERE status = 'active' AND is_vip = 0 AND remaining_seconds <= 0`); err != nil {
			return nil, err
		}
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	return expired, nil
}

// MergeUsers merges sourceUserID into targetUserID (moves MAC history + transactions, adds remaining time/spend).
func (s *Store) MergeUsers(targetUserID, sourceUserID int64) error {
	if targetUserID == sourceUserID {
		return errors.New("cannot merge user with itself")
	}
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	var srcRem, srcSpent int
	var srcStatus string
	var srcVIP int
	err = tx.QueryRow(`SELECT remaining_seconds, total_spent_php, status, is_vip FROM users WHERE id = ?`, sourceUserID).
		Scan(&srcRem, &srcSpent, &srcStatus, &srcVIP)
	if err != nil {
		return err
	}

	var tgtRem int
	var tgtStatus string
	if err := tx.QueryRow(`SELECT remaining_seconds, status FROM users WHERE id = ?`, targetUserID).
		Scan(&tgtRem, &tgtStatus); err != nil {
		return err
	}

	newRem := tgtRem + srcRem
	newStatus := tgtStatus
	if newStatus == "idle" && newRem > 0 {
		if srcStatus == "active" {
			newStatus = "active"
		} else {
			newStatus = "paused"
		}
	}

	if _, err := tx.Exec(
		`UPDATE users SET remaining_seconds = ?, total_spent_php = total_spent_php + ?, status = ?, is_vip = MAX(is_vip, ?) WHERE id = ?`,
		newRem, srcSpent, newStatus, srcVIP, targetUserID,
	); err != nil {
		return err
	}

	if _, err := tx.Exec(`UPDATE device_bindings SET user_id = ?, is_current = 0 WHERE user_id = ?`, targetUserID, sourceUserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE transactions SET user_id = ? WHERE user_id = ?`, targetUserID, sourceUserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`UPDATE vouchers SET redeemed_by_user_id = ? WHERE redeemed_by_user_id = ?`, targetUserID, sourceUserID); err != nil {
		return err
	}
	if _, err := tx.Exec(`DELETE FROM users WHERE id = ?`, sourceUserID); err != nil {
		return err
	}
	return tx.Commit()
}

// --- Bindings ---

func (s *Store) GetBindingByMAC(mac string) (*DeviceBinding, error) {
	mac = NormalizeMAC(mac)
	var b DeviceBinding
	var randInt, currInt int
	err := s.DB.QueryRow(
		`SELECT id, user_id, mac_address, ip_address, hostname, is_randomized, is_current, first_seen_at, last_seen_at
		 FROM device_bindings WHERE mac_address = ?`,
		mac,
	).Scan(&b.ID, &b.UserID, &b.MACAddress, &b.IPAddress, &b.Hostname, &randInt, &currInt, &b.FirstSeenAt, &b.LastSeenAt)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	b.IsRandomized = randInt != 0
	b.IsCurrent = currInt != 0
	return &b, nil
}

func (s *Store) ListBindingsByUser(userID int64, currentOnly bool) ([]*DeviceBinding, error) {
	q := `SELECT id, user_id, mac_address, ip_address, hostname, is_randomized, is_current, first_seen_at, last_seen_at FROM device_bindings WHERE user_id = ?`
	if currentOnly {
		q += ` AND is_current = 1`
	}
	q += ` ORDER BY last_seen_at DESC`
	rows, err := s.DB.Query(q, userID)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*DeviceBinding
	for rows.Next() {
		var b DeviceBinding
		var randInt, currInt int
		if err := rows.Scan(&b.ID, &b.UserID, &b.MACAddress, &b.IPAddress, &b.Hostname, &randInt, &currInt, &b.FirstSeenAt, &b.LastSeenAt); err != nil {
			return nil, err
		}
		b.IsRandomized = randInt != 0
		b.IsCurrent = currInt != 0
		out = append(out, &b)
	}
	return out, rows.Err()
}

func (s *Store) UpsertBinding(userID int64, mac, ip, hostname string, isRandomized bool, deactivateOthers bool) error {
	mac = NormalizeMAC(mac)
	now := time.Now().UTC()
	tx, err := s.DB.Begin()
	if err != nil {
		return err
	}
	defer tx.Rollback()

	if deactivateOthers {
		if _, err := tx.Exec(`UPDATE device_bindings SET is_current = 0 WHERE user_id = ? AND mac_address != ?`, userID, mac); err != nil {
			return err
		}
	}

	_, err = tx.Exec(
		`INSERT INTO device_bindings(user_id, mac_address, ip_address, hostname, is_randomized, is_current, first_seen_at, last_seen_at)
		 VALUES(?, ?, ?, ?, ?, 1, ?, ?)
		 ON CONFLICT(mac_address) DO UPDATE SET
			user_id = excluded.user_id,
			ip_address = excluded.ip_address,
			hostname = CASE WHEN excluded.hostname != '' THEN excluded.hostname ELSE device_bindings.hostname END,
			is_randomized = excluded.is_randomized,
			is_current = 1,
			last_seen_at = excluded.last_seen_at`,
		userID, mac, ip, hostname, boolToInt(isRandomized), now, now,
	)
	if err != nil {
		return err
	}
	return tx.Commit()
}

// --- Rates ---

func (s *Store) ListRates() ([]*Rate, error) {
	rows, err := s.DB.Query(`SELECT id, amount_php, duration_seconds, label, up_kbps, down_kbps, allow_pause FROM rates ORDER BY amount_php ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Rate
	for rows.Next() {
		var r Rate
		var ap int
		if err := rows.Scan(&r.ID, &r.AmountPHP, &r.DurationSeconds, &r.Label, &r.UpKbps, &r.DownKbps, &ap); err != nil {
			return nil, err
		}
		r.AllowPause = ap != 0
		out = append(out, &r)
	}
	return out, rows.Err()
}

func (s *Store) UpsertRate(r *Rate) error {
	if r.ID > 0 {
		_, err := s.DB.Exec(
			`UPDATE rates SET amount_php = ?, duration_seconds = ?, label = ?, up_kbps = ?, down_kbps = ?, allow_pause = ? WHERE id = ?`,
			r.AmountPHP, r.DurationSeconds, r.Label, r.UpKbps, r.DownKbps, boolToInt(r.AllowPause), r.ID,
		)
		return err
	}
	res, err := s.DB.Exec(
		`INSERT INTO rates(amount_php, duration_seconds, label, up_kbps, down_kbps, allow_pause) VALUES(?, ?, ?, ?, ?, ?)
		 ON CONFLICT(amount_php) DO UPDATE SET duration_seconds=excluded.duration_seconds, label=excluded.label, up_kbps=excluded.up_kbps, down_kbps=excluded.down_kbps, allow_pause=excluded.allow_pause`,
		r.AmountPHP, r.DurationSeconds, r.Label, r.UpKbps, r.DownKbps, boolToInt(r.AllowPause),
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	r.ID = id
	return nil
}

func (s *Store) DeleteRate(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM rates WHERE id = ?`, id)
	return err
}

// --- Vouchers ---

func (s *Store) CreateVouchers(count, durationSeconds, upKbps, downKbps int, prefix string) ([]*Voucher, error) {
	if count < 1 {
		count = 1
	}
	var created []*Voucher
	now := time.Now().UTC()
	for i := 0; i < count; i++ {
		code := strings.ToUpper(prefix + RandomHex(4))
		res, err := s.DB.Exec(
			`INSERT INTO vouchers(code, duration_seconds, up_kbps, down_kbps, created_at) VALUES(?, ?, ?, ?, ?)`,
			code, durationSeconds, upKbps, downKbps, now,
		)
		if err != nil {
			return nil, err
		}
		id, _ := res.LastInsertId()
		created = append(created, &Voucher{
			ID:              id,
			Code:            code,
			DurationSeconds: durationSeconds,
			UpKbps:          upKbps,
			DownKbps:        downKbps,
			CreatedAt:       now,
		})
	}
	return created, nil
}

func (s *Store) ListVouchers() ([]*Voucher, error) {
	rows, err := s.DB.Query(`SELECT id, code, duration_seconds, up_kbps, down_kbps, redeemed_by_user_id, redeemed_at, created_at FROM vouchers ORDER BY id DESC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Voucher
	for rows.Next() {
		var v Voucher
		var uid sql.NullInt64
		var rat sql.NullTime
		if err := rows.Scan(&v.ID, &v.Code, &v.DurationSeconds, &v.UpKbps, &v.DownKbps, &uid, &rat, &v.CreatedAt); err != nil {
			return nil, err
		}
		if uid.Valid {
			val := uid.Int64
			v.RedeemedByUserID = &val
		}
		if rat.Valid {
			t := rat.Time
			v.RedeemedAt = &t
		}
		out = append(out, &v)
	}
	return out, rows.Err()
}

func (s *Store) RedeemVoucher(code string, userID int64) (*Voucher, error) {
	code = strings.ToUpper(strings.TrimSpace(code))
	tx, err := s.DB.Begin()
	if err != nil {
		return nil, err
	}
	defer tx.Rollback()

	var v Voucher
	var uid sql.NullInt64
	err = tx.QueryRow(
		`SELECT id, code, duration_seconds, up_kbps, down_kbps, redeemed_by_user_id FROM vouchers WHERE code = ?`,
		code,
	).Scan(&v.ID, &v.Code, &v.DurationSeconds, &v.UpKbps, &v.DownKbps, &uid)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	if uid.Valid {
		return nil, errors.New("voucher already redeemed")
	}
	now := time.Now().UTC()
	if _, err := tx.Exec(`UPDATE vouchers SET redeemed_by_user_id = ?, redeemed_at = ? WHERE id = ?`, userID, now, v.ID); err != nil {
		return nil, err
	}
	if err := tx.Commit(); err != nil {
		return nil, err
	}
	v.RedeemedByUserID = &userID
	v.RedeemedAt = &now
	return &v, nil
}

func (s *Store) DeleteVoucher(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM vouchers WHERE id = ?`, id)
	return err
}

// --- Subvendos ---

func (s *Store) ListSubvendos() ([]*Subvendo, error) {
	rows, err := s.DB.Query(`SELECT id, name, code, secret, location, enabled, last_ip, last_seen_at, firmware_version, rssi FROM subvendos ORDER BY id ASC`)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Subvendo
	for rows.Next() {
		var sv Subvendo
		var en int
		var ls sql.NullTime
		if err := rows.Scan(&sv.ID, &sv.Name, &sv.Code, &sv.Secret, &sv.Location, &en, &sv.LastIP, &ls, &sv.FirmwareVersion, &sv.RSSI); err != nil {
			return nil, err
		}
		sv.Enabled = en != 0
		if ls.Valid {
			t := ls.Time
			sv.LastSeenAt = &t
		}
		out = append(out, &sv)
	}
	return out, rows.Err()
}

func (s *Store) GetSubvendoByCode(code string) (*Subvendo, error) {
	var sv Subvendo
	var en int
	var ls sql.NullTime
	err := s.DB.QueryRow(
		`SELECT id, name, code, secret, location, enabled, last_ip, last_seen_at, firmware_version, rssi FROM subvendos WHERE code = ?`,
		code,
	).Scan(&sv.ID, &sv.Name, &sv.Code, &sv.Secret, &sv.Location, &en, &sv.LastIP, &ls, &sv.FirmwareVersion, &sv.RSSI)
	if errors.Is(err, sql.ErrNoRows) {
		return nil, ErrNotFound
	}
	if err != nil {
		return nil, err
	}
	sv.Enabled = en != 0
	if ls.Valid {
		t := ls.Time
		sv.LastSeenAt = &t
	}
	return &sv, nil
}

func (s *Store) UpsertSubvendo(sv *Subvendo) error {
	if sv.Secret == "" {
		sv.Secret = RandomHex(16)
	}
	if sv.ID > 0 {
		_, err := s.DB.Exec(
			`UPDATE subvendos SET name = ?, code = ?, secret = ?, location = ?, enabled = ? WHERE id = ?`,
			sv.Name, sv.Code, sv.Secret, sv.Location, boolToInt(sv.Enabled), sv.ID,
		)
		return err
	}
	res, err := s.DB.Exec(
		`INSERT INTO subvendos(name, code, secret, location, enabled) VALUES(?, ?, ?, ?, ?)`,
		sv.Name, sv.Code, sv.Secret, sv.Location, boolToInt(sv.Enabled),
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	sv.ID = id
	return nil
}

func (s *Store) UpdateSubvendoTelemetry(code, ip, fw string, rssi int) error {
	_, err := s.DB.Exec(
		`UPDATE subvendos SET last_ip = ?, firmware_version = ?, rssi = ?, last_seen_at = ? WHERE code = ?`,
		ip, fw, rssi, time.Now().UTC(), code,
	)
	return err
}

func (s *Store) DeleteSubvendo(id int64) error {
	_, err := s.DB.Exec(`DELETE FROM subvendos WHERE id = ?`, id)
	return err
}

// --- Transactions & Stats ---

func (s *Store) RecordTransaction(tx *Transaction) error {
	now := time.Now().UTC()
	var svID sql.NullInt64
	if tx.SubvendoID != nil {
		svID = sql.NullInt64{Int64: *tx.SubvendoID, Valid: true}
	}
	res, err := s.DB.Exec(
		`INSERT INTO transactions(user_id, subvendo_id, type, amount_php, seconds_delta, note, created_at) VALUES(?, ?, ?, ?, ?, ?, ?)`,
		tx.UserID, svID, tx.Type, tx.AmountPHP, tx.SecondsDelta, tx.Note, now,
	)
	if err != nil {
		return err
	}
	id, _ := res.LastInsertId()
	tx.ID = id
	tx.CreatedAt = now
	return nil
}

func (s *Store) ListTransactions(limit int, subvendoCode, txType string) ([]*Transaction, error) {
	if limit <= 0 || limit > 500 {
		limit = 200
	}
	q := `SELECT t.id, t.user_id, COALESCE(u.display_name, ''), t.subvendo_id, COALESCE(sv.code, ''), t.type, t.amount_php, t.seconds_delta, t.note, t.created_at
		  FROM transactions t
		  LEFT JOIN users u ON u.id = t.user_id
		  LEFT JOIN subvendos sv ON sv.id = t.subvendo_id
		  WHERE 1=1`
	var args []any
	if subvendoCode != "" {
		q += ` AND sv.code = ?`
		args = append(args, subvendoCode)
	}
	if txType != "" {
		q += ` AND t.type = ?`
		args = append(args, txType)
	}
	q += ` ORDER BY t.id DESC LIMIT ?`
	args = append(args, limit)

	rows, err := s.DB.Query(q, args...)
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	var out []*Transaction
	for rows.Next() {
		var t Transaction
		var svID sql.NullInt64
		if err := rows.Scan(&t.ID, &t.UserID, &t.UserName, &svID, &t.SubvendoCode, &t.Type, &t.AmountPHP, &t.SecondsDelta, &t.Note, &t.CreatedAt); err != nil {
			return nil, err
		}
		if svID.Valid {
			v := svID.Int64
			t.SubvendoID = &v
		}
		out = append(out, &t)
	}
	return out, rows.Err()
}

func (s *Store) GetStats(onlineVendos int) (*StatsSummary, error) {
	var st StatsSummary
	st.OnlineVendos = onlineVendos
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE status = 'active'`).Scan(&st.ActiveUsers)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM users WHERE status = 'paused'`).Scan(&st.PausedUsers)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM users`).Scan(&st.TotalUsers)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(amount_php), 0) FROM transactions WHERE date(created_at, 'localtime') = date('now', 'localtime')`).Scan(&st.TodaySalesPHP)
	_ = s.DB.QueryRow(`SELECT COALESCE(SUM(amount_php), 0) FROM transactions`).Scan(&st.TotalSalesPHP)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM subvendos`).Scan(&st.TotalVendos)
	_ = s.DB.QueryRow(`SELECT COUNT(*) FROM vouchers WHERE redeemed_by_user_id IS NULL`).Scan(&st.UnusedVouchers)
	return &st, nil
}
