package helper

import (
	"strings"

	"github.com/maeneko/senboost/internal/helper/config"
	"github.com/maeneko/senboost/internal/strategies"
)

// StartupStrategy returns the strategy engine autostart should use: the last
// auto-probe recommendation when it still exists in the catalog, otherwise the
// last selected strategy, otherwise the default.
func StartupStrategy(cfg config.File) string {
	if id := strings.TrimSpace(cfg.RecommendedStrategyID); id != "" {
		if _, ok := strategies.Get(id); ok {
			return id
		}
	}
	if id := strings.TrimSpace(cfg.StrategyID); id != "" {
		return id
	}
	return config.DefaultStrategyID
}
