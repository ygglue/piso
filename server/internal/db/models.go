package db

import "time"

type User struct {
	ID               int64     `json:"id"`
	PublicID         string    `json:"public_id"`
	DisplayName      string    `json:"display_name"`
	DeviceToken      string    `json:"device_token"`
	FPHash           string    `json:"fp_hash"`
	DeviceModel      string    `json:"device_model"`
	DHCPHostname     string    `json:"dhcp_hostname"`
	RemainingSeconds int       `json:"remaining_seconds"`
	Status           string    `json:"status"` // idle | active | paused | banned
	IsVIP            bool      `json:"is_vip"`
	MultiDevice      bool      `json:"multi_device"`
	AutoPausedOutage bool      `json:"auto_paused_outage,omitempty"`
	UpKbps           int       `json:"up_kbps"`
	DownKbps         int       `json:"down_kbps"`
	TotalSpentPHP    int       `json:"total_spent_php"`
	Notes            string    `json:"notes"`
	CreatedAt        time.Time `json:"created_at"`
	LastSeenAt       time.Time `json:"last_seen_at"`

	// Derived fields for admin UI convenience
	CurrentMAC  string `json:"current_mac,omitempty"`
	CurrentIP   string `json:"current_ip,omitempty"`
	MACCount    int    `json:"mac_count,omitempty"`
}

type DeviceBinding struct {
	ID           int64     `json:"id"`
	UserID       int64     `json:"user_id"`
	MACAddress   string    `json:"mac_address"`
	IPAddress    string    `json:"ip_address"`
	Hostname     string    `json:"hostname"`
	IsRandomized bool      `json:"is_randomized"`
	IsCurrent    bool      `json:"is_current"`
	FirstSeenAt  time.Time `json:"first_seen_at"`
	LastSeenAt   time.Time `json:"last_seen_at"`
}

type Rate struct {
	ID              int64  `json:"id"`
	AmountPHP       int    `json:"amount_php"`
	DurationSeconds int    `json:"duration_seconds"`
	Label           string `json:"label"`
	UpKbps          int    `json:"up_kbps"`
	DownKbps        int    `json:"down_kbps"`
	AllowPause      bool   `json:"allow_pause"`
}

type Partner struct {
	ID        int64     `json:"id"`
	Name      string    `json:"name"`
	SharePct  int       `json:"share_pct"`
	Notes     string    `json:"notes"`
	CreatedAt time.Time `json:"created_at"`
}

type VoucherBatch struct {
	ID              int64     `json:"id"`
	Name            string    `json:"name"`
	PartnerID       *int64    `json:"partner_id"`
	PartnerName     string    `json:"partner_name,omitempty"`
	DurationSeconds int       `json:"duration_seconds"`
	AmountPHP       int       `json:"amount_php"`
	Prefix          string    `json:"prefix"`
	TotalCount      int       `json:"total_count"`
	UnusedCount     int       `json:"unused_count"`
	RedeemedCount   int       `json:"redeemed_count"`
	CreatedAt       time.Time `json:"created_at"`
}

type Voucher struct {
	ID               int64      `json:"id"`
	BatchID          *int64     `json:"batch_id"`
	Code             string     `json:"code"`
	DurationSeconds  int        `json:"duration_seconds"`
	AmountPHP        int        `json:"amount_php"`
	PartnerID        *int64     `json:"partner_id"`
	PartnerName      string     `json:"partner_name,omitempty"`
	UpKbps           int        `json:"up_kbps"`
	DownKbps         int        `json:"down_kbps"`
	RedeemedByUserID *int64     `json:"redeemed_by_user_id"`
	RedeemedByName   string     `json:"redeemed_by_name,omitempty"`
	RedeemedAt       *time.Time `json:"redeemed_at"`
	CreatedAt        time.Time  `json:"created_at"`
}

type Subvendo struct {
	ID              int64      `json:"id"`
	Name            string     `json:"name"`
	Code            string     `json:"code"`
	Secret          string     `json:"secret"`
	Location        string     `json:"location"`
	PartnerID       *int64     `json:"partner_id"`
	PartnerName     string     `json:"partner_name,omitempty"`
	Enabled         bool       `json:"enabled"`
	LastIP          string     `json:"last_ip"`
	LastSeenAt      *time.Time `json:"last_seen_at"`
	FirmwareVersion string     `json:"firmware_version"`
	RSSI            int        `json:"rssi"`
	Online          bool       `json:"online,omitempty"`
}

type Transaction struct {
	ID           int64     `json:"id"`
	UserID       int64     `json:"user_id"`
	UserName     string    `json:"user_name,omitempty"`
	SubvendoID   *int64    `json:"subvendo_id"`
	SubvendoCode string    `json:"subvendo_code,omitempty"`
	PartnerID    *int64    `json:"partner_id"`
	PartnerName  string    `json:"partner_name,omitempty"`
	Type         string    `json:"type"` // coin | voucher | admin_grant | admin_deduct
	AmountPHP    int       `json:"amount_php"`
	SecondsDelta int       `json:"seconds_delta"`
	Note         string    `json:"note"`
	CreatedAt    time.Time `json:"created_at"`
}

type UserLog struct {
	ID           int64     `json:"id"`
	UserID       int64     `json:"user_id"`
	UserPublicID string    `json:"user_public_id,omitempty"`
	UserName     string    `json:"user_name,omitempty"`
	DeviceModel  string    `json:"device_model,omitempty"`
	EventType    string    `json:"event_type"` // login | coin_add | voucher_redeem | pause | resume | session_expire | admin_time | ban | unban | merge
	Source       string    `json:"source"`     // portal | coinslot | voucher | admin | system
	SubvendoID   *int64    `json:"subvendo_id"`
	SubvendoCode string    `json:"subvendo_code,omitempty"`
	PartnerID    *int64    `json:"partner_id"`
	PartnerName  string    `json:"partner_name,omitempty"`
	AmountPHP    int       `json:"amount_php"`
	SecondsDelta int       `json:"seconds_delta"`
	IPAddress    string    `json:"ip_address"`
	MACAddress   string    `json:"mac_address"`
	Detail       string    `json:"detail"`
	CreatedAt    time.Time `json:"created_at"`
}

type DailyPartnerSales struct {
	Date            string  `json:"date"`
	PartnerID       *int64  `json:"partner_id"`
	PartnerName     string  `json:"partner_name"`
	SharePct        int     `json:"share_pct"`
	CoinPHP         int     `json:"coin_php"`
	CoinCount       int     `json:"coin_count"`
	VoucherPHP      int     `json:"voucher_php"`
	VoucherCount    int     `json:"voucher_count"`
	TotalPHP        int     `json:"total_php"`
	PartnerSharePHP float64 `json:"partner_share_php"`
	OwnerNetPHP     float64 `json:"owner_net_php"`
}

type SalesDayPoint struct {
	Date      string `json:"date"`
	AmountPHP int    `json:"amount_php"`
	Count     int    `json:"count"`
}

type SalesCard struct {
	Key             string          `json:"key"`
	Kind            string          `json:"kind"` // "coinslot" | "partner"
	ID              int64           `json:"id"`
	Code            string          `json:"code,omitempty"`
	Title           string          `json:"title"`
	Subtitle        string          `json:"subtitle"`
	Online          bool            `json:"online,omitempty"`
	SharePct        int             `json:"share_pct"`
	TodayPHP        int             `json:"today_php"`
	TotalPHP        int             `json:"total_php"`
	TxCount         int             `json:"tx_count"`
	PartnerSharePHP float64         `json:"partner_share_php"`
	OwnerNetPHP     float64         `json:"owner_net_php"`
	Series          []SalesDayPoint `json:"series"`
}

type StatsSummary struct {
	ActiveUsers    int `json:"active_users"`
	PausedUsers    int `json:"paused_users"`
	TotalUsers     int `json:"total_users"`
	TodaySalesPHP  int `json:"today_sales_php"`
	TotalSalesPHP  int `json:"total_sales_php"`
	OnlineVendos   int `json:"online_vendos"`
	TotalVendos    int `json:"total_vendos"`
	UnusedVouchers int `json:"unused_vouchers"`
}
