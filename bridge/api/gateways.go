package api

import (
	"net/http"
	"strings"

	"github.com/labstack/echo/v4"
	"github.com/matterbridge-org/matterbridge/bridge/config"
	"github.com/matterbridge-org/matterbridge/gateway/samechannel"
)

// Directions of a gateway member, named after the gateway config sections.
const (
	directionIn    = "in"
	directionOut   = "out"
	directionInOut = "inout"
)

// apiChannel is the channel the gateway gives every api account.
const apiChannel = "api"

// GatewayChannel is one channel of a gateway, by identifier only.
type GatewayChannel struct {
	Account   string `json:"account"`
	Channel   string `json:"channel"`
	Direction string `json:"direction"` // "in", "out" or "inout"
}

// GatewayInfo describes an enabled gateway that this API account belongs to.
type GatewayInfo struct {
	Name     string           `json:"name"`
	Channels []GatewayChannel `json:"channels"`
}

// gatewayChannel returns the channel of br as the running gateway names it.
// It repeats two rules of (*gateway.Gateway).mapChannelConfig, which this
// package cannot import (gateway -> gateway/bridgemap -> bridge/api): channels
// of api accounts become "api" and irc channels are lowercased.
func gatewayChannel(br config.Bridge) string {
	switch {
	case strings.HasPrefix(br.Account, "api."):
		return apiChannel
	case strings.HasPrefix(br.Account, "irc."):
		return strings.ToLower(br.Channel)
	default:
		return br.Channel
	}
}

// gatewaysOf returns the enabled gateways, samechannel gateways included,
// that list account, with the account and channel identifiers of every
// member as the router builds them: channels are normalised and a channel
// listed under several directions is reported once, as "inout". Channel
// options, tokens and other settings are never included.
func gatewaysOf(cfg config.Config, account string) []GatewayInfo {
	result := []GatewayInfo{}
	gateways := samechannel.New(cfg).GetConfig()
	gateways = append(gateways, cfg.BridgeValues().Gateway...)

	for _, gw := range gateways {
		if !gw.Enable {
			continue
		}

		info := GatewayInfo{Name: gw.Name, Channels: []GatewayChannel{}}
		seen := map[string]int{}
		member := false

		for _, group := range []struct {
			direction string
			bridges   []config.Bridge
		}{{directionIn, gw.In}, {directionOut, gw.Out}, {directionInOut, gw.InOut}} {
			for _, br := range group.bridges {
				member = member || br.Account == account
				channel := gatewayChannel(br)

				// Same key and merge rule as mapChannelConfig.
				key := channel + br.Account
				if idx, ok := seen[key]; ok {
					if info.Channels[idx].Direction != group.direction {
						info.Channels[idx].Direction = directionInOut
					}

					continue
				}

				seen[key] = len(info.Channels)
				info.Channels = append(info.Channels, GatewayChannel{
					Account:   br.Account,
					Channel:   channel,
					Direction: group.direction,
				})
			}
		}

		if member {
			result = append(result, info)
		}
	}

	return result
}

func (b *API) handleGateways(c echo.Context) error {
	return c.JSON(http.StatusOK, gatewaysOf(b.Config.Config, b.Account))
}
