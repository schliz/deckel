package handler

import (
	"encoding/json"
	"net/http"
	"strings"
)

// Client-side events emitted via HX-Trigger.
const (
	// EventCloseModal asks the client to close the open dialog.
	EventCloseModal = "deckel:closeModal"
	// EventBalanceChanged asks the client to refresh #header-stats.
	EventBalanceChanged = "deckel:balanceChanged"
)

// Trigger adds events to the HX-Trigger response header, merging with events
// already queued. It must be called before the response body is written.
func Trigger(w http.ResponseWriter, events ...string) {
	if len(events) == 0 {
		return
	}
	merged := map[string]any{}
	if cur := strings.TrimSpace(w.Header().Get("HX-Trigger")); cur != "" {
		if strings.HasPrefix(cur, "{") {
			_ = json.Unmarshal([]byte(cur), &merged)
		} else {
			for _, name := range strings.Split(cur, ",") {
				if name = strings.TrimSpace(name); name != "" {
					merged[name] = map[string]any{}
				}
			}
		}
	}
	for _, e := range events {
		if _, ok := merged[e]; !ok {
			merged[e] = map[string]any{}
		}
	}
	b, err := json.Marshal(merged)
	if err != nil {
		return
	}
	w.Header().Set("HX-Trigger", string(b))
}
