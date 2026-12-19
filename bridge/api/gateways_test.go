package api

import (
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/stretchr/testify/require"
)

func TestGatewaysOf(t *testing.T) {
	const hub = "api.hub"

	gateways := []config.Gateway{
		{
			Name:   "support",
			Enable: true,
			In:     []config.Bridge{{Account: hub, Channel: apiChannel}},
			InOut: []config.Bridge{
				{Account: "discord.dc", Channel: "help", Options: config.ChannelOptions{WebhookURL: "https://secret"}},
				{Account: "whatsapp.wa", Channel: "123@g.us"},
			},
		},
		{Name: "disabled", Enable: false, InOut: []config.Bridge{{Account: hub, Channel: apiChannel}}},
		{Name: "other", Enable: true, InOut: []config.Bridge{{Account: "irc.libera", Channel: "#x"}}},
	}

	require.Equal(t, []GatewayInfo{{
		Name: "support",
		Channels: []GatewayChannel{
			{Account: hub, Channel: apiChannel, Direction: directionIn},
			{Account: "discord.dc", Channel: "help", Direction: directionInOut},
			{Account: "whatsapp.wa", Channel: "123@g.us", Direction: directionInOut},
		},
	}}, gatewaysOf(gateways, hub))

	require.Equal(t, []GatewayInfo{}, gatewaysOf(gateways, "api.unknown"))
}
