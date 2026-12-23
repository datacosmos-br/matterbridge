// Command matterbridge-archive indexes again the WhatsApp history chunks kept
// in an archive directory, without a connection and without pairing again.
// Stop matterbridge first: the archive takes one writer.
package main

import (
	"context"
	"errors"
	"flag"
	"fmt"
	"io/fs"
	"log"
	"os"
	"path/filepath"

	bwhatsapp "github.com/matterbridge-org/matterbridge/bridge/whatsappmulti"
	"github.com/matterbridge-org/matterbridge/internal/archive"
)

var errNoChunks = errors.New("no history chunks")

func main() {
	dir := flag.String("dir", "", "archive directory, the ArchiveDir of the bridge")

	flag.Parse()

	if *dir == "" {
		log.Fatal("-dir is required")
	}

	count, err := reindex(*dir)
	log.Printf("indexed %d history chunks", count)

	if err != nil {
		log.Fatal(err)
	}
}

// reindex indexes every saved chunk, oldest first, and returns how many had no
// error. One bad chunk does not stop the others.
func reindex(dir string) (int, error) {
	raw := filepath.Join(dir, "raw")

	// The names start with the time, so the sorted entries are oldest first.
	chunks, err := fs.Glob(os.DirFS(raw), "*.pb")
	if err != nil {
		return 0, fmt.Errorf("list history chunks: %w", err)
	}

	// Checked before opening, which would create an archive in a mistyped path.
	if len(chunks) == 0 {
		return 0, fmt.Errorf("%w in %s", errNoChunks, raw)
	}

	store, err := archive.Open(dir)
	if err != nil {
		return 0, fmt.Errorf("open archive: %w", err)
	}

	var (
		count int
		errs  []error
	)

	for _, chunk := range chunks {
		err = bwhatsapp.IndexHistory(context.Background(), store, filepath.Join(raw, chunk))
		if err != nil {
			errs = append(errs, err)
			continue
		}

		count++
	}

	return count, errors.Join(append(errs, store.Close())...)
}
