package server

import (
	"strings"
	"testing"
)

func TestRoutingEngineSelection(t *testing.T) {
	for _, engine := range []string{"matrix", " MATRIX ", "carrier-pigeon"} {
		if _, err := New(t.Context(), Config{RoutingEngine: engine}); err == nil || !strings.Contains(err.Error(), "ROUTING_ENGINE") {
			t.Fatalf("engine %q was not rejected: %v", engine, err)
		}
	}
}
