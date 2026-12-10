package api

import (
	"encoding/json"
	"net/http"
	"regexp"
	"strings"
	"testing"

	"github.com/go-chi/chi/v5"
)

// TestOpenAPICoversRoutes keeps the spec and the router in step.
func TestOpenAPICoversRoutes(t *testing.T) {
	s := &Server{}
	routes := map[string]bool{}
	_ = chi.Walk(s.Handler().(chi.Routes), func(method, route string, _ http.Handler, _ ...func(http.Handler) http.Handler) error {
		if route == "/*" {
			return nil // the web app
		}
		routes[method+" "+route] = true
		return nil
	})
	documented := map[string]bool{}
	for _, rt := range routeTable {
		key := rt.method + " " + rt.path
		if documented[key] {
			t.Errorf("listed twice: %s", key)
		}
		documented[key] = true
		if !routes[key] {
			t.Errorf("documented but not routed: %s", key)
		}
	}
	for key := range routes {
		if !documented[key] {
			t.Errorf("routed but not documented: %s", key)
		}
	}
}

func TestOpenAPIDocument(t *testing.T) {
	raw := OpenAPI()
	var doc map[string]any
	if err := json.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	schemas := doc["components"].(map[string]any)["schemas"].(map[string]any)
	for _, m := range regexp.MustCompile(`"#/components/schemas/([^"]+)"`).FindAllStringSubmatch(string(raw), -1) {
		if _, ok := schemas[m[1]]; !ok {
			t.Errorf("dangling $ref %s", m[1])
		}
	}
	mon, _ := json.Marshal(schemas["MonitorView"])
	for _, field := range []string{`"intervalSec"`, `"uptime24h"`, `"status"`} {
		if !strings.Contains(string(mon), field) {
			t.Errorf("MonitorView lacks %s: %s", field, mon)
		}
	}
	user, _ := json.Marshal(schemas["User"])
	if strings.Contains(string(user), "password") || strings.Contains(string(user), "TOTPSecret") {
		t.Errorf("User schema leaks secrets: %s", user)
	}
}

func TestOpenAPIServed(t *testing.T) {
	h := newTestHub(t)
	resp, err := http.Get(h.URL + "/api/openapi.json")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var doc struct {
		OpenAPI string `json:"openapi"`
	}
	if resp.StatusCode != 200 || json.NewDecoder(resp.Body).Decode(&doc) != nil || doc.OpenAPI != "3.1.0" {
		t.Fatalf("openapi.json: %d %+v", resp.StatusCode, doc)
	}
}
