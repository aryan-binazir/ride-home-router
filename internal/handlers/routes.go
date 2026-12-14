package handlers

import (
	"context"
	"errors"
	"fmt"
	"html"
	"log/slog"
	"net/http"
	"net/url"
	"strconv"
	"strings"
	"time"

	"github.com/aryan-binazir/ride-home-router/internal/distance"
	"github.com/aryan-binazir/ride-home-router/internal/httpx"
	"github.com/aryan-binazir/ride-home-router/internal/routing"
)

type CalculateRoutesRequest struct {
	ParticipantIDs     []int64 `json:"participant_ids"`
	DriverIDs          []int64 `json:"driver_ids"`
	ActivityLocationID int64   `json:"activity_location_id"`
	RouteTime          string  `json:"route_time"`
	Mode               string  `json:"mode"`
}

type routeIntakePolicy struct {
	validateSelectionsFirst  bool
	alwaysRenderResultsHTML  bool
	warnOnShortage           bool
	staleEntityErrorsUseJSON bool
}

const (
	maxSelectionSize           = 500
	routeSolveTimeout          = 30 * time.Second
	messageCalculationTimedOut = "Calculating routes took too long. Select fewer people and try again."
)

var (
	errInvalidRouteActivityLocation = errors.New("invalid route activity location")
	errInvalidRouteSelection        = errors.New("invalid route selection")
	errParticipantSelectionTooLarge = errors.New("too many participants selected")
	errDriverSelectionTooLarge      = errors.New("too many drivers selected")
)

func routeSelectionLimitMessage(selection string) string {
	return fmt.Sprintf("Choose no more than %d %s.", maxSelectionSize, selection)
}

func routeCalculationTimeoutError(ctx context.Context, err error) error {
	if ctxErr := ctx.Err(); ctxErr != nil {
		return ctxErr
	}
	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		return err
	}
	return nil
}

func parseRouteTime(value string) (string, error) {
	trimmed := strings.TrimSpace(value)
	if trimmed == "" {
		return "", formError{messageChooseRouteTime}
	}
	if _, err := time.Parse("15:04", trimmed); err != nil {
		return "", formError{messageChooseValidRouteTime}
	}
	return trimmed, nil
}

func parseRouteForm(form url.Values) (CalculateRoutesRequest, error) {
	participantIDs, err := parseRouteIDs(form["participant_ids"], errParticipantSelectionTooLarge)
	if err != nil {
		return CalculateRoutesRequest{}, err
	}
	driverIDs, err := parseRouteIDs(form["driver_ids"], errDriverSelectionTooLarge)
	if err != nil {
		return CalculateRoutesRequest{}, err
	}
	req := CalculateRoutesRequest{ParticipantIDs: participantIDs, DriverIDs: driverIDs}
	if idStr := form.Get("activity_location_id"); idStr != "" {
		id, err := strconv.ParseInt(idStr, 10, 64)
		if err != nil {
			return CalculateRoutesRequest{}, errInvalidRouteActivityLocation
		}
		req.ActivityLocationID = id
	}
	req.RouteTime = form.Get("route_time")
	req.Mode = form.Get("mode")

	return req, nil
}

func parseRouteIDs(values []string, tooLarge error) ([]int64, error) {
	if len(values) > maxSelectionSize {
		return nil, tooLarge
	}
	ids := make([]int64, 0, len(values))
	seen := make(map[int64]struct{}, len(values))
	for _, value := range values {
		id, err := strconv.ParseInt(value, 10, 64)
		if err != nil || id <= 0 {
			return nil, errInvalidRouteSelection
		}
		if _, exists := seen[id]; exists {
			return nil, errInvalidRouteSelection
		}
		seen[id] = struct{}{}
		ids = append(ids, id)
	}
	return ids, nil
}

func routeFormValidationMessage(err error) string {
	if errors.Is(err, errInvalidRouteActivityLocation) {
		return messageChooseValidActivityLocation
	}
	if errors.Is(err, errParticipantSelectionTooLarge) {
		return routeSelectionLimitMessage("participants")
	}
	if errors.Is(err, errDriverSelectionTooLarge) {
		return routeSelectionLimitMessage("drivers")
	}
	return messageInvalidFormData
}

func (h *Handler) HandleCalculateRoutes(w http.ResponseWriter, r *http.Request) {
	var req CalculateRoutesRequest

	contentType := r.Header.Get(httpx.HeaderContentType)
	if httpx.HasFormContentType(contentType) {
		if err := r.ParseForm(); err != nil {
			slog.Info("Form parse failed", "component", "http", "method", "POST", "path", "/api/v1/routes/calculate", "error", fmt.Sprint(err))
			h.handleValidationError(w, r, messageInvalidFormData)
			return
		}
		var err error
		req, err = parseRouteForm(r.Form)
		if err != nil {
			h.handleValidationErrorHTMX(w, r, routeFormValidationMessage(err))
			return
		}
		slog.Info("Route calculation form parsed",
			"component", "http",
			"method", "POST",
			"path", "/api/v1/routes/calculate",
			"participants", req.ParticipantIDs,
			"drivers", req.DriverIDs,
		)
	} else {
		if err := httpx.DecodeJSON(r, &req); err != nil {
			slog.Info("Invalid JSON", "component", "http", "method", "POST", "path", "/api/v1/routes/calculate", "error", fmt.Sprint(err))
			h.handleValidationError(w, r, messageInvalidRequestBody)
			return
		}
	}

	h.runRouteIntake(w, r, req, routeIntakePolicy{
		validateSelectionsFirst:  true,
		alwaysRenderResultsHTML:  false,
		warnOnShortage:           true,
		staleEntityErrorsUseJSON: true,
	})
}

func (h *Handler) HandleCalculateRoutesWithOrgVehicles(w http.ResponseWriter, r *http.Request) {
	if err := r.ParseForm(); err != nil {
		slog.Info("Form parse failed",
			"component", "http",
			"method", "POST",
			"path", "/api/v1/routes/calculate-with-org-vehicles",
			"error", fmt.Sprint(err),
		)
		h.handleValidationErrorHTMX(w, r, messageInvalidFormData)
		return
	}

	req, err := parseRouteForm(r.Form)
	if err != nil {
		h.handleValidationErrorHTMX(w, r, routeFormValidationMessage(err))
		return
	}

	h.runRouteIntake(w, r, req, routeIntakePolicy{
		validateSelectionsFirst:  false,
		alwaysRenderResultsHTML:  true,
		warnOnShortage:           false,
		staleEntityErrorsUseJSON: false,
	})
}

func (h *Handler) runRouteIntake(w http.ResponseWriter, r *http.Request, req CalculateRoutesRequest, policy routeIntakePolicy) {
	validateSelections := func() bool {
		if len(req.ParticipantIDs) == 0 {
			slog.Info("Missing participants", "component", "http", "method", "POST", "path", r.URL.Path)
			h.handleValidationErrorHTMX(w, r, messageSelectAtLeastOneParticipant)
			return false
		}
		if len(req.DriverIDs) == 0 {
			slog.Info("Missing drivers", "component", "http", "method", "POST", "path", r.URL.Path)
			h.handleValidationErrorHTMX(w, r, messageSelectAtLeastOneDriver)
			return false
		}
		if len(req.ParticipantIDs) > maxSelectionSize {
			h.handleValidationErrorHTMX(w, r, routeSelectionLimitMessage("participants"))
			return false
		}
		if len(req.DriverIDs) > maxSelectionSize {
			h.handleValidationErrorHTMX(w, r, routeSelectionLimitMessage("drivers"))
			return false
		}
		return true
	}
	if policy.validateSelectionsFirst && !validateSelections() {
		return
	}

	routeTime, err := parseRouteTime(req.RouteTime)
	if err != nil {
		h.handleValidationErrorHTMX(w, r, err.Error())
		return
	}
	mode, err := normalizeRouteMode(req.Mode)
	if err != nil {
		h.handleValidationErrorHTMX(w, r, err.Error())
		return
	}
	orgVehicleAssignments, err := parseOrgVehicleAssignments(r.Form, req.DriverIDs)
	if err != nil {
		h.handleValidationErrorHTMX(w, r, err.Error())
		return
	}

	if !policy.validateSelectionsFirst && !validateSelections() {
		return
	}
	if req.ActivityLocationID == 0 {
		h.handleValidationErrorHTMX(w, r, messageChooseActivityLocationForEvent)
		return
	}

	slog.Info("Route calculation requested",
		"component", "http",
		"method", "POST",
		"path", r.URL.Path,
		"participants", len(req.ParticipantIDs),
		"drivers", len(req.DriverIDs),
		"org_assignments", len(orgVehicleAssignments),
		"mode", string(mode),
	)

	calculationCtx, cancel := context.WithTimeout(r.Context(), routeSolveTimeout)
	defer cancel()
	outcome := newRouteCalculation(h.DB, h.Router, h.RouteSession, h.Geocoder).calculate(calculationCtx, routeCalculationInput{
		ParticipantIDs:        req.ParticipantIDs,
		DriverIDs:             req.DriverIDs,
		ActivityLocationID:    req.ActivityLocationID,
		RouteTime:             routeTime,
		Mode:                  mode,
		OrgVehicleAssignments: orgVehicleAssignments,
	})
	if timeoutErr := routeCalculationTimeoutError(calculationCtx, outcome.Err); timeoutErr != nil {
		h.handleRouteCalculationError(w, r, timeoutErr)
		return
	}
	if outcome.Kind == routeCalculationValidationFailure {
		message := routeCalculationValidationMessage(outcome.Err)
		staleEntity := errors.Is(outcome.Err, errSomeParticipantsNotFound) || errors.Is(outcome.Err, errSomeDriversNotFound)
		if policy.staleEntityErrorsUseJSON && staleEntity {
			h.handleValidationError(w, r, message)
		} else {
			h.handleValidationErrorHTMX(w, r, message)
		}
		return
	}
	if outcome.Kind == routeCalculationInternalFailure {
		h.handleInternalError(w, r, outcome.Err)
		return
	}
	if outcome.Kind == routeCalculationRouteFailure {
		slog.Error("Route calculation failed", "component", "http", "method", "POST", "path", r.URL.Path, "error", outcome.Err.Error())
		h.handleRouteCalculationError(w, r, outcome.Err)
		return
	}
	if outcome.Kind == routeCalculationShortage {
		shortage := outcome.Shortage
		slog.Error("Routing failed",
			"component", "http",
			"method", "POST",
			"path", r.URL.Path,
			"participants", shortage.RoutingError.TotalParticipants,
			"unassigned", shortage.RoutingError.UnassignedCount,
			"capacity", shortage.RoutingError.TotalCapacity,
			"reason", shortage.RoutingError.Reason,
		)
		if policy.alwaysRenderResultsHTML || h.isHTMX(r) {
			if policy.warnOnShortage {
				message := messageHouseholdsDoNotFit
				if seatsNeeded := shortage.RoutingError.TotalParticipants - shortage.RoutingError.TotalCapacity; seatsNeeded > 0 {
					message = messageNotEnoughCapacity(seatsNeeded)
				}
				h.setHTMXToast(w, message, toastTypeWarning)
			}
			h.renderTemplate(w, "capacity_shortage", buildCapacityShortageViewData(
				shortage.RoutingError,
				shortage.Drivers,
				shortage.AvailableOrgVehicles,
				shortage.ParticipantIDs,
				shortage.DriverIDs,
				shortage.ActivityLocation,
				string(shortage.Mode),
				shortage.UseMiles,
				shortage.RouteTime,
				shortage.OrgVehicleAssignments,
				shortage.DriverOrgVehicles,
			))
			return
		}
		h.handleRoutingError(w, r, shortage.RoutingError)
		return
	}

	result := outcome.Result
	session := outcome.Session
	// Activity is best effort. A failed write must not discard a usable plan.
	recordCtx, stop := context.WithTimeout(r.Context(), time.Second)
	if err := h.DB.RouteCalculations().Record(recordCtx); err != nil {
		slog.Warn("Failed to record route calculation", "error", err)
	}
	stop()
	slog.Info("Routes calculated",
		"component", "http",
		"method", "POST",
		"path", r.URL.Path,
		"drivers", result.Summary.TotalDriversUsed,
		"org_vehicles", result.Summary.OrgVehiclesUsed,
	)

	timings := h.routeTimings(calculationCtx, session, allRouteIndexes(session))
	if policy.alwaysRenderResultsHTML || h.isHTMX(r) {
		h.setHTMXToast(w, messageRoutesCalculated(result.Summary.TotalDriversUsed), toastTypeSuccess)
		view := h.buildTimedRouteResultsView(session, timings)
		view.ReviewerFeedback = h.collectsReviewerNotes(r)
		h.renderTemplate(w, "route_results", view)
		return
	}
	h.writeJSON(w, http.StatusOK, h.routeCalculationResponse(session, timings))
}

func routeCalculationValidationMessage(err error) string {
	switch {
	case errors.Is(err, errCoordinateRefresh):
		return messageCoordinateRefreshFailed
	case errors.Is(err, errActivityLocationNotFound):
		return messageSelectedActivityLocationNotFoundChooseAnother
	case errors.Is(err, errSomeParticipantsNotFound):
		return messageStaleRiders
	case errors.Is(err, errSomeDriversNotFound):
		return messageStaleDrivers
	case errors.Is(err, errSelectedVanNotFound):
		return errSelectedVanNotFound.Error()
	case errors.Is(err, distance.ErrTooManyDistancePairs):
		return messageTooManyForOneCalculation
	case errors.Is(err, distance.ErrProviderNotConfigured):
		return messageRouteCalculationNotConfigured
	case errors.Is(err, context.DeadlineExceeded), errors.Is(err, context.Canceled):
		return messageCalculationTimedOut
	case distance.IsTemporary(err):
		return messageRouteCalculationUnavailable
	default:
		if _, ok := errors.AsType[*routing.ErrRoutingFailed](err); ok {
			return messageHouseholdsDoNotFit
		}
		if _, ok := errors.AsType[*distance.ErrDistanceCalculationFailed](err); ok {
			return messageRouteCalculationUnavailable
		}
		return messageGenericInternalError
	}
}

func (h *Handler) handleRouteCalculationError(w http.ResponseWriter, r *http.Request, err error) {
	message := routeCalculationValidationMessage(err)
	status := http.StatusServiceUnavailable
	code := "DISTANCE_PROVIDER_FAILED"

	if errors.Is(err, context.DeadlineExceeded) || errors.Is(err, context.Canceled) {
		message = messageCalculationTimedOut
		code = "CALCULATION_TIMED_OUT"
	} else if errors.Is(err, errCoordinateRefresh) {
		code = "COORDINATE_REFRESH_FAILED"
	} else if errors.Is(err, distance.ErrTooManyDistancePairs) {
		status = http.StatusBadRequest
		code = "TOO_MANY_DISTANCE_PAIRS"
	} else if errors.Is(err, distance.ErrProviderNotConfigured) {
		message = messageRouteCalculationNotConfigured
		status = http.StatusServiceUnavailable
		code = "DISTANCE_PROVIDER_NOT_CONFIGURED"
	}

	if h.isHTMX(r) {
		h.setHTMXToast(w, message, toastTypeError)
		w.Header().Set(httpx.HeaderContentType, httpx.MediaTypeHTML)
		w.WriteHeader(status)
		_, _ = w.Write([]byte(`<div class="alert alert-warning">` + html.EscapeString(message) + `</div>`))
		return
	}

	h.writeError(w, r, status, code, message, nil)
}
