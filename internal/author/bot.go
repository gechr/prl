package author

import (
	"strings"

	"github.com/gechr/clog"
	"github.com/gechr/prl/internal/config"
	"github.com/gechr/prl/internal/github"
	"github.com/gechr/prl/internal/plugin"
)

func DiscoverBots(cfg *config.Config) map[string]bool {
	bots := make(map[string]bool)

	plug, err := plugin.Discover(cfg)
	if err != nil {
		clog.Debug().Err(err).Msg("Skipping plugin bot resolution")
		return bots
	}

	pluginBots, err := plug.ResolveBots()
	if err != nil {
		clog.Debug().Err(err).Msg("Skipping plugin bot resolution")
		return bots
	}

	for _, username := range pluginBots {
		bots[strings.ToLower(trimBotSuffix(username))] = true
	}

	return bots
}

func NormalizeBot(username string, bots map[string]bool) string {
	if strings.HasSuffix(strings.ToLower(username), github.BotSuffix) {
		return username
	}
	if bots[strings.ToLower(username)] {
		return username + github.BotSuffix
	}
	return username
}

func trimBotSuffix(username string) string {
	if trimmed, ok := strings.CutSuffix(username, github.BotSuffix); ok {
		return trimmed
	}
	return username
}
