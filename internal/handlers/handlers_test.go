package handlers

import (
	"context"
	"errors"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type triggerHeader struct {
	ShowToast struct {
		Message string `json:"message"`
		Type    string `json:"type"`
	} `json:"showToast"`
}

func TestNoSwapConflictIncludesReadableMessage(t *testing.T) {
	h := &Handler{}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/routes/move", nil)
	r.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.handleHTMXErrorNoSwap(w, r, 409, "CONFLICT", "Review <this> plan and try again.")
	if w.Code != 409 || !strings.Contains(w.Body.String(), "Review &lt;this&gt; plan and try again.") {
		t.Fatalf("response: %d %s", w.Code, w.Body.String())
	}
}

func TestInternalErrorContractDoesNotLeak(t *testing.T) {
	h := &Handler{}
	r := httptest.NewRequestWithContext(context.Background(), http.MethodPost, "/api/v1/participants", nil)
	r.Header.Set("HX-Request", "true")
	w := httptest.NewRecorder()
	h.renderError(w, r, errors.New(`ERROR: relation "x" does not exist (SQLSTATE 42P01)`))
	if strings.Contains(w.Body.String(), "SQLSTATE") {
		t.Fatalf("internal error leaked: %s", w.Body.String())
	}
	if !strings.Contains(w.Header().Get("HX-Trigger"), "showToast") {
		t.Fatal("missing toast")
	}
}
