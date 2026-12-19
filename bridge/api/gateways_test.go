package api

import (
	"io"
	"testing"

	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/sirupsen/logrus"
	"github.com/stretchr/testify/require"
)

const (
	gatewaysHub   = "api.hub"
	gatewaysSlack = "slack.sl"
)

func gatewaysConfig(t *testing.T, toml string) config.Config {
	t.Helper()

	logger := logrus.New()
	logger.SetOutput(io.Discard)

	return config.NewConfigFromString(logger, []byte(toml))
}

func TestGatewaysOf(t *testing.T) {
	cfg := gatewaysConfig(t, `
[[gateway]]
name = "support"
enable = true
  [[gateway.in]]
  account = "api.hub"
  channel = "api"
  [[gateway.inout]]
  account = "discord.dc"
  channel = "help"
    [gateway.inout.options]
    webhookurl = "https://secret"
  [[gateway.inout]]
  account = "whatsapp.wa"
  channel = "123@g.us"

[[gateway]]
name = "disabled"
enable = false
  [[gateway.inout]]
  account = "api.hub"
  channel = "api"

[[gateway]]
name = "other"
enable = true
  [[gateway.inout]]
  account = "irc.libera"
  channel = "#x"
`)

	require.Equal(t, []GatewayInfo{{
		Name: "support",
		Channels: []GatewayChannel{
			{Account: gatewaysHub, Channel: apiChannel, Direction: directionIn},
			{Account: "discord.dc", Channel: "help", Direction: directionInOut},
			{Account: "whatsapp.wa", Channel: "123@g.us", Direction: directionInOut},
		},
	}}, gatewaysOf(cfg, gatewaysHub))

	require.Equal(t, []GatewayInfo{}, gatewaysOf(cfg, "api.unknown"))
}

// Channels are reported as the running gateway names them: api accounts on
// "api" whatever the config says, irc channels lowercased.
func TestGatewaysOfNormalisesChannels(t *testing.T) {
	cfg := gatewaysConfig(t, `
[[gateway]]
name = "norm"
enable = true
  [[gateway.inout]]
  account = "api.hub"
  channel = "anything"
  [[gateway.inout]]
  account = "irc.libera"
  channel = "#MixedCase"
  [[gateway.inout]]
  account = "slack.sl"
  channel = "General"
`)

	require.Equal(t, []GatewayInfo{{
		Name: "norm",
		Channels: []GatewayChannel{
			{Account: gatewaysHub, Channel: apiChannel, Direction: directionInOut},
			{Account: "irc.libera", Channel: "#mixedcase", Direction: directionInOut},
			{Account: gatewaysSlack, Channel: "General", Direction: directionInOut},
		},
	}}, gatewaysOf(cfg, gatewaysHub))
}

// A channel listed more than once is reported once, in first-seen order; when
// its directions differ it is "inout".
func TestGatewaysOfMergesDuplicates(t *testing.T) {
	cfg := gatewaysConfig(t, `
[[gateway]]
name = "dup"
enable = true
  [[gateway.in]]
  account = "irc.libera"
  channel = "#Room"
  [[gateway.in]]
  account = "api.hub"
  channel = "api"
  [[gateway.in]]
  account = "slack.sl"
  channel = "a"
  [[gateway.in]]
  account = "slack.sl"
  channel = "a"
  [[gateway.out]]
  account = "irc.libera"
  channel = "#room"
`)

	require.Equal(t, []GatewayInfo{{
		Name: "dup",
		Channels: []GatewayChannel{
			{Account: "irc.libera", Channel: "#room", Direction: directionInOut},
			{Account: gatewaysHub, Channel: apiChannel, Direction: directionIn},
			{Account: gatewaysSlack, Channel: "a", Direction: directionIn},
		},
	}}, gatewaysOf(cfg, gatewaysHub))
}

// Samechannel gateways are gateways of the router too, listed before the
// [[gateway]] entries as the router builds them.
func TestGatewaysOfIncludesSameChannelGateways(t *testing.T) {
	cfg := gatewaysConfig(t, `
[[gateway]]
name = "plain"
enable = true
  [[gateway.inout]]
  account = "api.hub"
  channel = "api"

[[samechannelgateway]]
name = "same"
enable = true
accounts = ["api.hub", "slack.sl"]
channels = ["general"]

[[samechannelgateway]]
name = "sameoff"
enable = false
accounts = ["api.hub", "slack.sl"]
channels = ["general"]
`)

	require.Equal(t, []GatewayInfo{
		{
			Name: "same",
			Channels: []GatewayChannel{
				{Account: gatewaysHub, Channel: apiChannel, Direction: directionInOut},
				{Account: gatewaysSlack, Channel: "general", Direction: directionInOut},
			},
		},
		{
			Name:     "plain",
			Channels: []GatewayChannel{{Account: gatewaysHub, Channel: apiChannel, Direction: directionInOut}},
		},
	}, gatewaysOf(cfg, gatewaysHub))
}
