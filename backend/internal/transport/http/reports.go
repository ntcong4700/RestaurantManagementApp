package http

import (
	"context"
	"errors"
	"net/http"
	"net/url"
	"strconv"
	"time"

	"github.com/go-chi/chi/v5"

	auth "restaurant-management-app/internal/auth/domain"
	"restaurant-management-app/internal/reports/domain"
)

type ReportUseCases interface {
	CheckAccess(context.Context, string) error
	Daily(context.Context, string, domain.Filter) (domain.Report, error)
}
type reportHandler struct{ reports ReportUseCases }

func WithReports(reports ReportUseCases) Option {
	h := &reportHandler{reports: reports}
	return func(r *chi.Mux) { r.With(h.guard).Get("/api/v1/reports/revenue/daily", h.daily) }
}
func (h *reportHandler) guard(next http.Handler) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		ctx, cancel := context.WithTimeout(r.Context(), 10*time.Second)
		defer cancel()
		r = r.WithContext(ctx)
		if err := h.reports.CheckAccess(ctx, bearer(r)); err != nil {
			reportError(w, r, err)
			return
		}
		next.ServeHTTP(w, r)
	})
}
func reportError(w http.ResponseWriter, r *http.Request, err error) {
	switch {
	case errors.Is(err, auth.ErrUnauthorized):
		authError(w, r, auth.ErrUnauthorized)
	case errors.Is(err, auth.ErrForbidden):
		writeError(w, r, http.StatusForbidden, "forbidden", "Reports are restricted to root")
	case errors.Is(err, auth.ErrPasswordChangeRequired):
		writeError(w, r, http.StatusForbidden, "password_change_required", "Password change required")
	case errors.Is(err, domain.ErrInvalidInput):
		writeError(w, r, http.StatusBadRequest, "bad_request", "Invalid report date range or pagination")
	case errors.Is(err, domain.ErrOverflow):
		writeError(w, r, http.StatusUnprocessableEntity, "report_overflow", "Report exceeds int64 limits; narrow the date range")
	default:
		writeError(w, r, http.StatusInternalServerError, "internal_error", "Internal server error")
	}
}
func reportFilter(raw string) (domain.Filter, error) {
	filter := domain.Filter{Limit: 20}
	query, err := url.ParseQuery(raw)
	if err != nil {
		return filter, domain.ErrInvalidInput
	}
	for key, values := range query {
		if len(values) != 1 || values[0] == "" {
			return filter, domain.ErrInvalidInput
		}
		switch key {
		case "from":
			filter.From = values[0]
		case "to":
			filter.To = values[0]
		case "limit", "offset":
			number, err := strconv.Atoi(values[0])
			if err != nil {
				return filter, domain.ErrInvalidInput
			}
			if key == "limit" {
				filter.Limit = number
			} else {
				filter.Offset = number
			}
		default:
			return filter, domain.ErrInvalidInput
		}
	}
	return filter, nil
}
func (h *reportHandler) daily(w http.ResponseWriter, r *http.Request) {
	filter, err := reportFilter(r.URL.RawQuery)
	if err != nil {
		reportError(w, r, err)
		return
	}
	report, err := h.reports.Daily(r.Context(), bearer(r), filter)
	if err != nil {
		reportError(w, r, err)
		return
	}
	writeJSON(w, http.StatusOK, report)
}
