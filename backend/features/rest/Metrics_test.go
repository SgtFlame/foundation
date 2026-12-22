package rest

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/SgtFlame/foundation/backend/features/metrics/metricstest"
	"github.com/gin-gonic/gin"
)

// Requests are counted by their route's pattern; a scan's addresses are
// one series, and a panic is a 500 that is counted.
func TestRequestsAreMeasured(t *testing.T) {
	gin.SetMode(gin.TestMode)
	r := gin.New()
	r.Use(Middleware(), Recovery())
	r.GET("/things/:id", func(c *gin.Context) {
		if c.Param("id") == "7" {
			panic("oh no")
		}
		c.String(http.StatusOK, "hello")
	})
	before := metricstest.Read(t)
	get := func(path string) int {
		w := httptest.NewRecorder()
		r.ServeHTTP(w, httptest.NewRequest(http.MethodGet, path, nil))
		return w.Code
	}
	for i := range 5 {
		get(fmt.Sprintf("/things/%d", i))
	}
	if code := get("/things/7"); code != http.StatusInternalServerError {
		t.Errorf("a panic answered %d", code)
	}
	for i := range 200 {
		get(fmt.Sprintf("/wp-admin/%d.php", i))
	}
	now := metricstest.Read(t)
	for series, want := range map[string]float64{
		`axiom_request_total{route="GET /things/:id",outcome="ok"}`:  5,
		`axiom_request_total{route="GET /things/:id",outcome="5xx"}`: 1,
		`axiom_request_total{route="other",outcome="4xx"}`:           200,
		`axiom_request_sent_bytes_total{route="GET /things/:id"}`:    25,
		`axiom_panics_total{type="request"}`:                         1,
	} {
		if got := now.Since(before, series); got != want {
			t.Errorf("%s grew by %v, want %v", series, got, want)
		}
	}
	if got := now.Series("axiom_request_total") - before.Series("axiom_request_total"); got > 3 {
		t.Errorf("%d new series for two routes", got)
	}
}
