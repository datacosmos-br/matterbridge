// Command matterbridge-configgen expands the WhatsApp chat inventory into
// per-chat gateways in a matterbridge configuration.
package main

import (
	"flag"
	"log"
	"os/exec"
	"time"

	"github.com/matterbridge-org/matterbridge/gateway/configgen"
)

func main() {
	inventory := flag.String("inventory", "", "path of the WhatsApp inventory JSON")
	configPath := flag.String("config", "", "matterbridge TOML file to update")
	selection := flag.String("selection", "", "optional JSON allow/deny selection")
	whatsappAccount := flag.String("whatsapp-account", "whatsapp.mine", "WhatsApp bridge account")
	apiAccount := flag.String("api-account", "api.local", "API bridge account")
	watch := flag.Bool("watch", false, "regenerate when the inventory changes")
	interval := flag.Duration("interval", 5*time.Second, "poll interval in watch mode")
	onChange := flag.String("on-change", "", "command run after a change (for example a restart)")

	flag.Parse()

	if *inventory == "" || *configPath == "" {
		log.Fatal("both -inventory and -config are required")
	}

	sync := func() {
		changed, err := configgen.Sync(*inventory, *configPath, *selection, *whatsappAccount, *apiAccount)
		if err != nil {
			log.Printf("sync failed: %v", err)
			return
		}

		if !changed {
			return
		}

		log.Printf("gateways regenerated in %s", *configPath)

		if *onChange == "" {
			return
		}

		err = exec.Command("sh", "-c", *onChange).Run() //nolint:gosec // operator-supplied command
		if err != nil {
			log.Printf("on-change failed: %v", err)
		}
	}

	sync()

	if !*watch {
		return
	}

	ticker := time.NewTicker(*interval)
	defer ticker.Stop()

	for range ticker.C {
		sync()
	}
}
