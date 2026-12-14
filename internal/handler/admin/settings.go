package admin

import (
	"context"
	"errors"
	"fmt"
	"log/slog"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/jackc/pgx/v5"

	"github.com/schliz/deckel/internal/auth"
	"github.com/schliz/deckel/internal/handler"
	"github.com/schliz/deckel/internal/ledger"
	"github.com/schliz/deckel/internal/middleware"
	"github.com/schliz/deckel/internal/model"
	"github.com/schliz/deckel/internal/money"
	"github.com/schliz/deckel/internal/service/reminders"
	"github.com/schliz/deckel/internal/store"
)

// AdminSettingsPageData is the view model for the admin settings page.
type AdminSettingsPageData struct {
	User              *auth.RequestUser
	Settings          *model.Settings
	CSRFToken         string
	ActivePage        string
	LowBalanceWarning bool
	AnonymizationRuns []model.AnonymizationRun
	// SMTPPasswordSet reports whether an SMTP password is stored. The password
	// itself is never rendered (Settings.SMTPPassword is blanked).
	SMTPPasswordSet bool
}

// AdminSettingsPage renders the admin settings page.
func (h *Handler) AdminSettingsPage(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	user := auth.UserFromContext(ctx)
	db := h.Store.DB()

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("admin settings: get settings: %w", err)
	}

	anonymizationRuns, err := store.ListAnonymizationRuns(ctx, db, 10)
	if err != nil {
		return fmt.Errorf("admin settings: list anonymization runs: %w", err)
	}

	passwordSet := settings.SMTPPassword != ""
	settings.SMTPPassword = ""

	data := AdminSettingsPageData{
		User:              user,
		Settings:          settings,
		CSRFToken:         middleware.CSRFTokenFromContext(ctx),
		ActivePage:        "admin-settings",
		LowBalanceWarning: handler.IsLowBalance(user, settings),
		AnonymizationRuns: anonymizationRuns,
		SMTPPasswordSet:   passwordSet,
	}

	h.Renderer.Page(w, r, "admin/settings", data)
	return nil
}

// settingsAmount parses a euro settings field. signed fields (warning limit,
// custom booking bounds) may be negative.
func settingsAmount(raw string, signed bool, label string) (int64, error) {
	var v int64
	var err error
	if signed {
		v, err = money.ParseEuroSigned(raw, ledger.MaxLimitCents)
	} else {
		v, err = money.ParseEuro(raw, ledger.MaxLimitCents)
	}
	if err != nil {
		if errors.Is(err, money.ErrAmbiguous) || errors.Is(err, money.ErrTooLarge) {
			return 0, &handler.ValidationError{Message: label + ": " + err.Error()}
		}
		return 0, &handler.ValidationError{Message: "Ungültiger Wert für " + label}
	}
	return v, nil
}

// changedSettings lists the names of the form fields that differ between old
// and updated. Secrets are reported by name only, never by value.
func changedSettings(old, updated *model.Settings) []string {
	var changed []string
	add := func(name string, differs bool) {
		if differs {
			changed = append(changed, name)
		}
	}
	add("warning_limit", old.WarningLimit != updated.WarningLimit)
	add("hard_spending_limit", old.HardSpendingLimit != updated.HardSpendingLimit)
	add("hard_limit_enabled", old.HardLimitEnabled != updated.HardLimitEnabled)
	add("custom_tx_min", old.CustomTxMin != updated.CustomTxMin)
	add("custom_tx_max", old.CustomTxMax != updated.CustomTxMax)
	add("max_item_quantity", old.MaxItemQuantity != updated.MaxItemQuantity)
	add("cancellation_minutes", old.CancellationMinutes != updated.CancellationMinutes)
	add("pagination_size", old.PaginationSize != updated.PaginationSize)
	add("anonymize_after_months", old.AnonymizeAfterMonths != updated.AnonymizeAfterMonths)
	add("auto_anonymize_enabled", old.AutoAnonymizeEnabled != updated.AutoAnonymizeEnabled)
	add("reminder_schedule", old.ReminderSchedule != updated.ReminderSchedule)
	add("reminder_weekday", old.ReminderWeekday != updated.ReminderWeekday)
	add("reminder_monthday", old.ReminderMonthday != updated.ReminderMonthday)
	add("reminder_limit_type", old.ReminderLimitType != updated.ReminderLimitType)
	add("statement_email_enabled", old.StatementEmailEnabled != updated.StatementEmailEnabled)
	add("kiosk_hide_balances", old.KioskHideBalances != updated.KioskHideBalances)
	add("show_leaderboard", old.ShowLeaderboard != updated.ShowLeaderboard)
	add("anonymize_descriptions", old.AnonymizeDescriptions != updated.AnonymizeDescriptions)
	add("smtp_host", old.SMTPHost != updated.SMTPHost)
	add("smtp_port", old.SMTPPort != updated.SMTPPort)
	add("smtp_user", old.SMTPUser != updated.SMTPUser)
	add("smtp_password", old.SMTPPassword != updated.SMTPPassword)
	add("smtp_from", old.SMTPFrom != updated.SMTPFrom)
	add("smtp_from_name", old.SMTPFromName != updated.SMTPFromName)
	add("email_subject", old.EmailSubject != updated.EmailSubject)
	add("email_template", old.EmailTemplate != updated.EmailTemplate)
	return changed
}

// automationSettings are the settings fields of the "Automatisierung" section.
type automationSettings struct {
	AutoAnonymize     bool
	ReminderSchedule  string
	ReminderWeekday   int
	ReminderMonthday  int
	ReminderLimitType string
	StatementEmail    bool
	KioskHideBalances bool
	ShowLeaderboard   bool
	AnonymizeDescs    bool
}

// parseAutomation reads and validates the automation fields. anonymizeMonths
// and smtpHost come from the same form: auto-anonymization needs a retention
// period and scheduled mails need an SMTP host.
func parseAutomation(get func(string) string, anonymizeMonths int, smtpHost string) (automationSettings, error) {
	a := automationSettings{
		AutoAnonymize:     get("auto_anonymize_enabled") == "true",
		ReminderSchedule:  get("reminder_schedule"),
		ReminderLimitType: get("reminder_limit_type"),
		StatementEmail:    get("statement_email_enabled") == "true",
		KioskHideBalances: get("kiosk_hide_balances") == "true",
		ShowLeaderboard:   get("show_leaderboard") == "true",
		AnonymizeDescs:    get("anonymize_descriptions") == "true",
	}
	if a.ReminderSchedule == "" {
		a.ReminderSchedule = "off"
	}
	if a.ReminderLimitType == "" {
		a.ReminderLimitType = reminders.LimitWarning
	}
	switch a.ReminderSchedule {
	case "off", "weekly", "monthly":
	default:
		return a, &handler.ValidationError{Message: "Ungültiger Erinnerungsrhythmus"}
	}
	switch a.ReminderLimitType {
	case reminders.LimitWarning, reminders.LimitHard:
	default:
		return a, &handler.ValidationError{Message: "Ungültiges Limit für Erinnerungen"}
	}

	// The day fields are always stored; an empty field keeps the default.
	var err error
	if a.ReminderWeekday, err = atoiDefault(get("reminder_weekday"), 1); err != nil || a.ReminderWeekday < 1 || a.ReminderWeekday > 7 {
		return a, &handler.ValidationError{Message: "Erinnerungs-Wochentag muss zwischen 1 und 7 liegen"}
	}
	if a.ReminderMonthday, err = atoiDefault(get("reminder_monthday"), 1); err != nil || a.ReminderMonthday < 1 || a.ReminderMonthday > 28 {
		return a, &handler.ValidationError{Message: "Erinnerungs-Tag im Monat muss zwischen 1 und 28 liegen"}
	}

	if a.AutoAnonymize && anonymizeMonths <= 0 {
		return a, &handler.ValidationError{Message: "Automatische Anonymisierung benötigt eine Anonymisierungsfrist größer 0"}
	}
	if (a.ReminderSchedule != "off" || a.StatementEmail) && strings.TrimSpace(smtpHost) == "" {
		return a, &handler.ValidationError{Message: "Für geplante E-Mails muss ein SMTP-Host konfiguriert sein"}
	}
	return a, nil
}

func atoiDefault(s string, def int) (int, error) {
	if strings.TrimSpace(s) == "" {
		return def, nil
	}
	return strconv.Atoi(strings.TrimSpace(s))
}

// SaveSettings handles POST /admin/settings to update all settings.
func (h *Handler) SaveSettings(w http.ResponseWriter, r *http.Request) error {
	// Parse Euro fields to cents.
	warningLimit, err := settingsAmount(r.FormValue("warning_limit"), true, "Warnlimit")
	if err != nil {
		return err
	}
	hardSpendingLimit, err := settingsAmount(r.FormValue("hard_spending_limit"), false, "Ausgabelimit")
	if err != nil {
		return err
	}
	customTxMin, err := settingsAmount(r.FormValue("custom_tx_min"), true, "Eigenbuchung Min")
	if err != nil {
		return err
	}
	customTxMax, err := settingsAmount(r.FormValue("custom_tx_max"), true, "Eigenbuchung Max")
	if err != nil {
		return err
	}
	if customTxMin > customTxMax {
		return &handler.ValidationError{Message: "Eigenbuchung Min darf nicht größer als Max sein"}
	}

	// Parse integer fields.
	maxItemQuantity, err := strconv.Atoi(r.FormValue("max_item_quantity"))
	if err != nil || maxItemQuantity < 1 || maxItemQuantity > 100 {
		return &handler.ValidationError{Message: "Max Anzahl muss zwischen 1 und 100 liegen"}
	}
	cancellationMinutes, err := strconv.Atoi(r.FormValue("cancellation_minutes"))
	if err != nil || cancellationMinutes < 0 || cancellationMinutes > 10080 {
		return &handler.ValidationError{Message: "Stornofrist muss zwischen 0 und 10080 Minuten liegen"}
	}
	paginationSize, err := strconv.Atoi(r.FormValue("pagination_size"))
	if err != nil || paginationSize < 1 || paginationSize > 500 {
		return &handler.ValidationError{Message: "Seitengröße muss zwischen 1 und 500 liegen"}
	}
	anonymizeAfterMonths, err := strconv.Atoi(r.FormValue("anonymize_after_months"))
	if err != nil || anonymizeAfterMonths < 0 || anonymizeAfterMonths > 120 {
		return &handler.ValidationError{Message: "Anonymisierungsfrist muss zwischen 0 und 120 Monaten liegen (0 = deaktiviert)"}
	}

	// Parse SMTP fields.
	smtpPort, err := strconv.Atoi(r.FormValue("smtp_port"))
	if err != nil || smtpPort < 1 || smtpPort > 65535 {
		return &handler.ValidationError{Message: "SMTP Port muss zwischen 1 und 65535 liegen"}
	}

	// Checkbox: present means true, absent means false.
	hardLimitEnabled := r.FormValue("hard_limit_enabled") == "true"

	// Parse and validate text fields.
	smtpHost := strings.TrimSpace(r.FormValue("smtp_host"))
	if err := handler.ValidateTextLen(smtpHost, 255, "SMTP Host"); err != nil {
		return err
	}
	smtpUser := strings.TrimSpace(r.FormValue("smtp_user"))
	if err := handler.ValidateTextLen(smtpUser, 255, "SMTP User"); err != nil {
		return err
	}
	smtpFrom := strings.TrimSpace(r.FormValue("smtp_from"))
	if err := handler.ValidateTextLen(smtpFrom, 255, "SMTP From"); err != nil {
		return err
	}
	smtpFromName := strings.TrimSpace(r.FormValue("smtp_from_name"))
	if err := handler.ValidateTextLen(smtpFromName, 255, "Absender-Name"); err != nil {
		return err
	}
	emailSubject := strings.TrimSpace(r.FormValue("email_subject"))
	if err := handler.ValidateTextLen(emailSubject, 255, "Betreff"); err != nil {
		return err
	}
	emailTemplate := strings.TrimSpace(r.FormValue("email_template"))
	if err := handler.ValidateTextLen(emailTemplate, 10000, "E-Mail-Template"); err != nil {
		return err
	}

	automation, err := parseAutomation(r.FormValue, anonymizeAfterMonths, smtpHost)
	if err != nil {
		return err
	}

	passwordInput := r.FormValue("smtp_password")
	clearPassword := r.FormValue("smtp_password_clear") == "true"

	s := &model.Settings{
		WarningLimit:         warningLimit,
		HardSpendingLimit:    hardSpendingLimit,
		HardLimitEnabled:     hardLimitEnabled,
		CustomTxMin:          customTxMin,
		CustomTxMax:          customTxMax,
		MaxItemQuantity:      maxItemQuantity,
		CancellationMinutes:  cancellationMinutes,
		PaginationSize:       paginationSize,
		SMTPHost:             smtpHost,
		SMTPPort:             smtpPort,
		SMTPUser:             smtpUser,
		SMTPFrom:             smtpFrom,
		SMTPFromName:         smtpFromName,
		EmailSubject:         emailSubject,
		EmailTemplate:        emailTemplate,
		AnonymizeAfterMonths: anonymizeAfterMonths,

		AutoAnonymizeEnabled:  automation.AutoAnonymize,
		ReminderSchedule:      automation.ReminderSchedule,
		ReminderWeekday:       automation.ReminderWeekday,
		ReminderMonthday:      automation.ReminderMonthday,
		ReminderLimitType:     automation.ReminderLimitType,
		StatementEmailEnabled: automation.StatementEmail,
		KioskHideBalances:     automation.KioskHideBalances,
		ShowLeaderboard:       automation.ShowLeaderboard,
		AnonymizeDescriptions: automation.AnonymizeDescs,
	}

	ctx := r.Context()
	user := auth.UserFromContext(ctx)

	err = h.Store.WithTx(ctx, func(tx pgx.Tx) error {
		old, err := store.GetSettings(ctx, tx)
		if err != nil {
			return err
		}

		// An empty password field keeps the stored password; the explicit
		// clear checkbox removes it.
		switch {
		case clearPassword:
			s.SMTPPassword = ""
		case passwordInput == "":
			s.SMTPPassword = old.SMTPPassword
		default:
			s.SMTPPassword = passwordInput
		}

		if err := store.UpdateSettings(ctx, tx, s); err != nil {
			return err
		}
		return audit(ctx, tx, user, "settings.update", "settings", 0, map[string]any{
			"changed": changedSettings(old, s),
		})
	})
	if err != nil {
		return fmt.Errorf("save settings: %w", err)
	}

	h.Renderer.Fragment(w, r, "toast", map[string]string{
		"Type":    "success",
		"Message": "Einstellungen gespeichert",
	})
	return nil
}

// reminderTexts returns the modal title and the limit description for a limit type.
func reminderTexts(settings *model.Settings, limitType string) (title, description string) {
	if limitType == reminders.LimitWarning {
		return "Erinnerung: Warnlimit", fmt.Sprintf("unter dem Warnlimit (%s)", money.Format(settings.WarningLimit))
	}
	return "Erinnerung: Ausgabelimit", fmt.Sprintf("unter dem Ausgabelimit (%s)", money.Format(-settings.HardSpendingLimit))
}

// SendRemindersModal renders a confirmation modal showing how many users would receive reminders.
func (h *Handler) SendRemindersModal(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := h.Store.DB()

	limitType := r.URL.Query().Get("type")
	if limitType != reminders.LimitWarning && limitType != reminders.LimitHard {
		return &handler.ValidationError{Message: "Ungültiger Typ"}
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("send reminders modal: get settings: %w", err)
	}
	rcpts, err := reminders.Recipients(ctx, db, settings, limitType)
	if err != nil {
		return fmt.Errorf("send reminders modal: %w", err)
	}
	count := len(rcpts)
	title, description := reminderTexts(settings, limitType)

	data := map[string]any{
		"Title":     title,
		"Message":   fmt.Sprintf("Erinnerungsmail an %d Nutzer %s senden?", count, description),
		"PostURL":   "/admin/settings/send-reminders?type=" + limitType,
		"CSRFToken": middleware.CSRFTokenFromContext(ctx),
		"Count":     count,
	}

	h.Renderer.Fragment(w, r, "confirm-send-reminders-modal", data)
	return nil
}

// reminderTimeout bounds one background reminder run.
const reminderTimeout = 15 * time.Minute

// SendReminders validates the request and starts the reminder mailing in a
// background task; the response returns immediately. The result is logged
// and written to the audit log.
func (h *Handler) SendReminders(w http.ResponseWriter, r *http.Request) error {
	ctx := r.Context()
	db := h.Store.DB()
	user := auth.UserFromContext(ctx)

	limitType := r.URL.Query().Get("type")
	if limitType != reminders.LimitWarning && limitType != reminders.LimitHard {
		return &handler.ValidationError{Message: "Ungültiger Typ"}
	}

	settings, err := store.GetSettings(ctx, db)
	if err != nil {
		return fmt.Errorf("send reminders: get settings: %w", err)
	}
	if _, err := reminders.ParseTemplate(settings.EmailTemplate); err != nil {
		return &handler.ValidationError{Message: "E-Mail-Template ist ungültig: " + err.Error()}
	}
	rcpts, err := reminders.Recipients(ctx, db, settings, limitType)
	if err != nil {
		return fmt.Errorf("send reminders: %w", err)
	}
	if len(rcpts) == 0 {
		handler.Trigger(w, handler.EventCloseModal)
		h.Renderer.Fragment(w, r, "toast", map[string]string{
			"Type":    "info",
			"Message": "Keine Empfänger unter dem gewählten Limit",
		})
		return nil
	}

	if err := audit(ctx, db, user, "reminders.send_started", "", 0, map[string]any{
		"type": limitType, "recipients": len(rcpts),
	}); err != nil {
		return fmt.Errorf("send reminders: audit: %w", err)
	}

	// The request context is cancelled when the response is written, so the
	// mailing runs on the Base's background context (cancelled at shutdown).
	st := h.Store
	h.Go(func(root context.Context) {
		bgCtx, cancel := context.WithTimeout(root, reminderTimeout)
		defer cancel()

		sent, failed, err := reminders.SendTo(bgCtx, reminders.NewMailer(settings), settings, rcpts)
		details := map[string]any{"type": limitType, "sent": sent, "failed": failed}
		if err != nil {
			details["error"] = err.Error()
			slog.Error("reminders: run aborted", "type", limitType, "sent", sent, "failed", failed, "error", err)
		} else {
			slog.Info("reminders: run finished", "type", limitType, "sent", sent, "failed", failed)
		}
		// The result must be recorded even if the run was cancelled.
		actx, acancel := context.WithTimeout(context.WithoutCancel(bgCtx), 10*time.Second)
		defer acancel()
		if err := audit(actx, st.DB(), user, "reminders.send_finished", "", 0, details); err != nil {
			slog.Error("reminders: audit result", "error", err)
		}
	})

	handler.Trigger(w, handler.EventCloseModal)
	h.Renderer.Fragment(w, r, "toast", map[string]string{
		"Type":    "success",
		"Message": "Versand an " + strconv.Itoa(len(rcpts)) + " Empfänger gestartet",
	})
	return nil
}
