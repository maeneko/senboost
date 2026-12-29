package helper

import (
	"testing"

	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/strategies"
)

func TestStartupStrategyRecommendedWins(t *testing.T) {
	all := strategies.All()
	if len(all) < 2 {
		t.Fatalf("catalog has %d strategies, need at least 2", len(all))
	}
	recommended, selected := all[0].ID, all[1].ID
	got := StartupStrategy(config.File{StrategyID: selected, RecommendedStrategyID: recommended})
	if got != recommended {
		t.Fatalf("StartupStrategy = %q, want recommended %q", got, recommended)
	}
	// Surrounding spaces are trimmed before the catalog check.
	got = StartupStrategy(config.File{StrategyID: selected, RecommendedStrategyID: "  " + recommended + " "})
	if got != recommended {
		t.Fatalf("StartupStrategy with padded recommendation = %q, want %q", got, recommended)
	}
}

func TestStartupStrategyUnknownRecommendedFallsBackToStrategyID(t *testing.T) {
	selected := strategies.All()[0].ID
	for _, recommended := range []string{"", "   ", "no-such-strategy"} {
		got := StartupStrategy(config.File{StrategyID: selected, RecommendedStrategyID: recommended})
		if got != selected {
			t.Errorf("recommended %q: StartupStrategy = %q, want strategyId %q", recommended, got, selected)
		}
	}
}

func TestStartupStrategyEmptyStrategyIDFallsBackToDefault(t *testing.T) {
	got := StartupStrategy(config.File{})
	if got != config.DefaultStrategyID {
		t.Fatalf("StartupStrategy = %q, want default %q", got, config.DefaultStrategyID)
	}
}
