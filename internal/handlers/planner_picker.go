package handlers

import (
	"net/http"
	"slices"
	"strconv"
	"strings"

	"github.com/aryan-binazir/ride-home-router/internal/models"
)

const rosterPageSize = 50

func pickerWindow(total, requested int) (start, end, next, previous int) {
	start = max(0, requested)
	if total == 0 {
		start = 0
	} else if start >= total {
		start = (total - 1) / rosterPageSize * rosterPageSize
	}
	end = min(total, start+rosterPageSize)
	if end < total {
		next = end
	}
	previous = max(0, start-rosterPageSize)
	return
}

func (h *Handler) HandlePlannerPicker(w http.ResponseWriter, r *http.Request) {
	kind := strings.TrimPrefix(r.URL.Path, "/api/v1/planner/")
	if kind != "drivers" && kind != "participants" {
		h.handleNotFoundHTMX(w, r, "Picker not found")
		return
	}
	if err := r.ParseForm(); err != nil {
		h.handleValidationErrorHTMX(w, r, messageInvalidRequestBody)
		return
	}
	name := "participant_ids"
	if kind == "drivers" {
		name = "driver_ids"
	}
	ids := parsePickerIDs(r.Form[name])
	if len(ids) > maxSelectionSize {
		h.handleValidationErrorHTMX(w, r, routeSelectionLimitMessage("people"))
		return
	}
	selected := make(map[int64]bool, len(ids))
	for _, id := range ids {
		selected[id] = true
	}
	labels := parsePickerIDs(r.Form["label_ids"])
	search := strings.TrimSpace(r.Form.Get("search"))
	offset, _ := strconv.Atoi(r.Form.Get("offset"))
	selectAll := r.Form.Get("select") == "all"
	view := IndexPageView{PagedPickers: true, AssignedVehicles: map[int64]*models.OrganizationVehicle{}}
	if kind == "participants" {
		if selectAll {
			matching, err := h.DB.Participants().ListIDs(r.Context(), search, labels)
			if err != nil {
				h.handleInternalError(w, r, err)
				return
			}
			for _, id := range matching {
				selected[id] = true
			}
		}
		ids = selectedPickerIDs(selected)
		if len(ids) > maxSelectionSize {
			h.handleValidationErrorHTMX(w, r, routeSelectionLimitMessage("people"))
			return
		}
		people, total, err := h.DB.Participants().ListPage(r.Context(), search, labels, rosterPageSize, offset)
		if err != nil {
			h.handleInternalError(w, r, err)
			return
		}
		view.SelectedParticipants = map[int64]bool{}
		visible := make([]int64, len(people))
		for i, person := range people {
			visible[i] = person.ID
			if selected[person.ID] {
				view.SelectedParticipants[person.ID] = true
			}
		}
		view.ParticipantLabels, err = h.DB.Labels().ListLabelIDsForParticipantIDs(r.Context(), visible)
		if err != nil {
			h.handleInternalError(w, r, err)
			return
		}
		offPage, err := h.DB.Participants().GetByIDs(r.Context(), offPagePickerIDs(ids, visible))
		if err != nil {
			h.handleInternalError(w, r, err)
			return
		}
		for _, person := range offPage {
			view.SelectedParticipants[person.ID] = true
			view.HiddenParticipants = append(view.HiddenParticipants, person.ID)
		}
		view.Participants = people
		view.PickerOffset, _, view.ParticipantNext, view.PickerPrevious = pickerWindow(total, offset)
	} else {
		if selectAll {
			matching, err := h.DB.Drivers().ListIDs(r.Context(), search, labels)
			if err != nil {
				h.handleInternalError(w, r, err)
				return
			}
			for _, id := range matching {
				selected[id] = true
			}
		}
		ids = selectedPickerIDs(selected)
		if len(ids) > maxSelectionSize {
			h.handleValidationErrorHTMX(w, r, routeSelectionLimitMessage("people"))
			return
		}
		drivers, total, err := h.DB.Drivers().ListPage(r.Context(), search, labels, rosterPageSize, offset)
		if err != nil {
			h.handleInternalError(w, r, err)
			return
		}
		view.SelectedDrivers = map[int64]bool{}
		visible := make([]int64, len(drivers))
		for i, driver := range drivers {
			visible[i] = driver.ID
			if selected[driver.ID] {
				view.SelectedDrivers[driver.ID] = true
			}
		}
		view.DriverLabels, err = h.DB.Labels().ListLabelIDsForDriverIDs(r.Context(), visible)
		if err != nil {
			h.handleInternalError(w, r, err)
			return
		}
		view.HiddenDrivers, err = h.DB.Drivers().GetByIDs(r.Context(), offPagePickerIDs(ids, visible))
		if err != nil {
			h.handleInternalError(w, r, err)
			return
		}
		for _, driver := range view.HiddenDrivers {
			view.SelectedDrivers[driver.ID] = true
		}
		assignments, err := parseOrgVehicleAssignments(r.Form, ids)
		if err != nil {
			h.handleValidationErrorHTMX(w, r, err.Error())
			return
		}
		view.AssignedVehicles, _, err = loadAssignedOrgVehicles(r.Context(), h.DB.OrganizationVehicles(), assignments)
		if err != nil {
			h.handleInternalError(w, r, err)
			return
		}
		view.Drivers = drivers
		view.PickerOffset, _, view.DriverNext, view.PickerPrevious = pickerWindow(total, offset)
	}
	h.renderTemplate(w, "index.html#planner_"+kind, view)
}

// offPagePickerIDs keeps the selected IDs the loaded page does not already show as live.
func offPagePickerIDs(selected, visible []int64) []int64 {
	return slices.DeleteFunc(slices.Clone(selected), func(id int64) bool { return slices.Contains(visible, id) })
}

func selectedPickerIDs(selected map[int64]bool) []int64 {
	ids := make([]int64, 0, len(selected))
	for id, on := range selected {
		if on {
			ids = append(ids, id)
		}
	}
	slices.Sort(ids)
	return ids
}

func parsePickerIDs(values []string) []int64 {
	seen := make(map[int64]bool, len(values))
	ids := make([]int64, 0, len(values))
	for _, value := range values {
		id, err := strconv.ParseInt(value, 10, 64)
		if err == nil && id > 0 && !seen[id] {
			seen[id] = true
			ids = append(ids, id)
		}
	}
	return ids
}
