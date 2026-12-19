package api

import (
	"net/http"

	"github.com/labstack/echo/v4"
	"github.com/matterbridge-org/matterbridge/bridge/config"
)

// Directions of a gateway member, named after the gateway config sections.
const (
	directionIn    = "in"
	directionOut   = "out"
	directionInOut = "inout"
)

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

// gatewaysOf returns the enabled gateways that list account, with the
// account and channel identifiers of every member. Channel options, tokens
// and other settings are never included.
func gatewaysOf(gateways []config.Gateway, account string) []GatewayInfo {
	result := []GatewayInfo{}

	for _, gw := range gateways {
		if !gw.Enable {
			continue
		}

		info := GatewayInfo{Name: gw.Name, Channels: []GatewayChannel{}}
		member := false

		for _, group := range []struct {
			direction string
			bridges   []config.Bridge
		}{{directionIn, gw.In}, {directionOut, gw.Out}, {directionInOut, gw.InOut}} {
			for _, br := range group.bridges {
				member = member || br.Account == account
				info.Channels = append(info.Channels, GatewayChannel{
					Account:   br.Account,
					Channel:   br.Channel,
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
	return c.JSON(http.StatusOK, gatewaysOf(b.Config.Config.BridgeValues().Gateway, b.Account))
}
