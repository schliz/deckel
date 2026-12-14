package model

import "time"

type User struct {
	ID                    int64
	Email                 string
	FullName              string
	GivenName             string
	FamilyName            string
	IsBarteamer           bool
	IsAdmin               bool
	IsKiosk               bool
	IsActive              bool
	SpendingLimitDisabled bool
	CreatedAt             time.Time
	UpdatedAt             time.Time
}

type UserWithBalance struct {
	User
	Balance          int64
	BalanceCarryover int64
}

type Category struct {
	ID        int64
	Name      string
	SortOrder int
	CreatedAt time.Time
}

type Item struct {
	ID             int64
	CategoryID     int64
	Name           string
	PriceBarteamer int64
	PriceHelfer    int64
	SortOrder      int
	DeletedAt      *time.Time
	CreatedAt      time.Time
	UpdatedAt      time.Time
}

type Transaction struct {
	ID              int64
	UserID          *int64
	Amount          int64
	ItemTitle       *string
	UnitPrice       *int64
	Quantity        *int
	Description     *string
	Type            string
	CancelledAt     *time.Time
	CancelsID       *int64
	CreatedByUserID *int64
	CreatedAt       time.Time
	AnonymizedAt    *time.Time
}

type TransactionWithUser struct {
	Transaction
	UserName  string
	UserEmail string
}

type AnonymizationRun struct {
	ID               int64
	ExecutedAt       time.Time
	CutoffDate       time.Time
	TransactionCount int
	UserCount        int
	ExecutedBy       string
}

type Settings struct {
	ID                   int
	WarningLimit         int64
	HardSpendingLimit    int64
	HardLimitEnabled     bool
	CustomTxMin          int64
	CustomTxMax          int64
	MaxItemQuantity      int
	CancellationMinutes  int
	PaginationSize       int
	SMTPHost             string
	SMTPPort             int
	SMTPUser             string
	SMTPPassword         string
	SMTPFrom             string
	SMTPFromName         string
	EmailSubject         string
	EmailTemplate        string
	UpdatedAt            time.Time
	AnonymizeAfterMonths int

	// Automation (background jobs). All off by default.
	AutoAnonymizeEnabled  bool
	ReminderSchedule      string // "off", "weekly" or "monthly"
	ReminderWeekday       int    // 1 (Monday) .. 7 (Sunday)
	ReminderMonthday      int    // 1 .. 28
	ReminderLimitType     string // "warning" or "hard"
	StatementEmailEnabled bool

	// KioskHideBalances hides balances on the kiosk (privacy mode).
	KioskHideBalances bool

	// ShowLeaderboard shows members the total balance and their rank in the
	// header stats. Admins always see them.
	ShowLeaderboard bool
	// AnonymizeDescriptions makes anonymization runs also replace the free-text
	// description of the anonymized rows with a neutral text.
	AnonymizeDescriptions bool
}
