package handlers

import (
	"net/http"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/access"
)

type calculationDay struct {
	Date  string
	Label string
	Times []time.Time
}

func (h *Handler) HandleRouteActivity(w http.ResponseWriter, r *http.Request) {
	w.Header().Set("Cache-Control", "no-store")
	if !access.IsAdmin(r.Context()) {
		http.Error(w, "Forbidden", http.StatusForbidden)
		return
	}
	eastern, err := time.LoadLocation("America/New_York")
	if err != nil {
		h.handleInternalError(w, r, err)
		return
	}
	now := time.Now().In(eastern)
	before := now
	if raw := r.URL.Query().Get("before"); raw != "" {
		before, err = time.ParseInLocation(time.DateOnly, raw, eastern)
		if err != nil {
			http.Error(w, "Invalid date", http.StatusBadRequest)
			return
		}
	}

	const pageSize = 14
	times, err := h.DB.RouteCalculations().List(r.Context(), before, pageSize+1)
	if err != nil {
		h.handleInternalError(w, r, err)
		return
	}
	var page struct {
		Days []calculationDay
		Next string
	}
	today, yesterday := now.Format(time.DateOnly), now.AddDate(0, 0, -1).Format(time.DateOnly)
	for _, at := range times {
		date := at.Format(time.DateOnly)
		n := len(page.Days)
		if n == 0 || date != page.Days[n-1].Date {
			if n == pageSize {
				page.Next = page.Days[n-1].Date
				break
			}
			label := at.Weekday().String()
			switch date {
			case today:
				label = "Today"
			case yesterday:
				label = "Yesterday"
			}
			page.Days = append(page.Days, calculationDay{Date: date, Label: label})
		}
		day := &page.Days[len(page.Days)-1]
		day.Times = append(day.Times, at)
	}
	h.renderTemplate(w, "route_activity", page)
}
