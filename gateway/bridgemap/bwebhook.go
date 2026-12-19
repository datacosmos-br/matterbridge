//go:build !nowebhook

package bridgemap

import (
	bwebhook "github.com/matterbridge-org/matterbridge/bridge/webhook"
)

func init() { //nolint:gochecknoinits
	FullMap["webhook"] = bwebhook.New
}
