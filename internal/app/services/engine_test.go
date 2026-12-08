package services

import "testing"

func TestStrategiesExposesCatalog(t *testing.T) {
	service := NewEngineService(Deps{})
	list := service.Strategies()
	if len(list) != 24 {
		t.Fatalf("strategies = %d, want 24", len(list))
	}
	seen := make(map[string]string, len(list))
	for _, item := range list {
		if item.ID == "" || item.Name == "" {
			t.Fatalf("empty strategy entry: %+v", item)
		}
		seen[item.ID] = item.Name
	}
	if seen["alt"] != "ALT" || seen["general"] != "Стандартная" {
		t.Fatalf("unexpected names: alt=%q general=%q", seen["alt"], seen["general"])
	}
}
