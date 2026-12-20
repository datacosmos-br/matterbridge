// Package hubconfig reads and replaces matterbridge's TOML configuration file
// for the hub's admin API: reads come back with secrets masked, writes are
// validated and published atomically.
package hubconfig

import (
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"reflect"
	"strings"
	"sync"

	"github.com/pelletier/go-toml/v2"
)

// Masked replaces every secret value in GET /config output. A PUT carrying it
// is rejected: secrets belong in MATTERBRIDGE_* environment overrides.
const Masked = "***"

// secretSuffixes are matched case-insensitively against the end of a key.
var secretSuffixes = []string{"token", "password", "secret", "apikey", "key", "webhookurl", "credentials"}

// InvalidError is a rejected PUT body; its message names the first defect.
type InvalidError struct{ msg string }

func (e *InvalidError) Error() string { return e.msg }

func invalid(format string, args ...any) error {
	return &InvalidError{msg: fmt.Sprintf(format, args...)}
}

// Store owns one configuration file and serializes access to it.
type Store struct {
	mu   sync.Mutex
	path string
}

// Open checks that path is absolute and holds valid TOML.
func Open(path string) (*Store, error) {
	if !filepath.IsAbs(path) {
		return nil, fmt.Errorf("config path %q is not absolute", path)
	}

	s := &Store{path: path}
	if _, err := s.load(); err != nil {
		return nil, err
	}

	return s, nil
}

// Masked returns the file as TOML with every secret value replaced by Masked.
func (s *Store) Masked() (string, error) {
	s.mu.Lock()
	defer s.mu.Unlock()

	tree, err := s.load()
	if err != nil {
		return "", err
	}

	maskSecrets(tree)

	out, err := toml.Marshal(tree)
	if err != nil {
		return "", err
	}

	return string(out), nil
}

// Replace validates body and atomically replaces the file with it. It
// reports whether the accounts or gateways changed, which matterbridge only
// picks up on restart. On any error the file is left untouched.
func (s *Store) Replace(body []byte) (restartRequired bool, err error) {
	var next map[string]any
	if err := toml.Unmarshal(body, &next); err != nil {
		return false, invalid("invalid TOML: %v", err)
	}

	if containsMasked(next) {
		return false, invalid("body contains the masked value %q; set secrets through MATTERBRIDGE_* environment variables instead", Masked)
	}

	if err := validate(next); err != nil {
		return false, err
	}

	s.mu.Lock()
	defer s.mu.Unlock()

	prev, err := s.load()
	if err != nil {
		return false, err
	}

	if err := writeAtomic(s.path, body); err != nil {
		return false, err
	}

	return !reflect.DeepEqual(accounts(prev), accounts(next)) ||
		!reflect.DeepEqual(prev["gateway"], next["gateway"]) ||
		!reflect.DeepEqual(prev["samechannelgateway"], next["samechannelgateway"]), nil
}

func (s *Store) load() (map[string]any, error) {
	raw, err := os.ReadFile(s.path)
	if err != nil {
		return nil, err
	}

	var tree map[string]any
	if err := toml.Unmarshal(raw, &tree); err != nil {
		return nil, fmt.Errorf("parse %s: %w", s.path, err)
	}

	return tree, nil
}

func isSecret(key string) bool {
	key = strings.ToLower(key)
	for _, suffix := range secretSuffixes {
		if strings.HasSuffix(key, suffix) {
			return true
		}
	}

	return false
}

func maskSecrets(node any) {
	switch v := node.(type) {
	case map[string]any:
		for key, child := range v {
			if isSecret(key) {
				v[key] = Masked
			} else {
				maskSecrets(child)
			}
		}
	case []any:
		for _, child := range v {
			maskSecrets(child)
		}
	}
}

func containsMasked(node any) bool {
	switch v := node.(type) {
	case string:
		return v == Masked
	case map[string]any:
		for _, child := range v {
			if containsMasked(child) {
				return true
			}
		}
	case []any:
		for _, child := range v {
			if containsMasked(child) {
				return true
			}
		}
	}

	return false
}

// accounts returns the set of "proto.name" account tables.
func accounts(tree map[string]any) map[string]bool {
	set := map[string]bool{}

	for proto, section := range tree {
		table, ok := section.(map[string]any)
		if !ok || proto == "general" {
			continue
		}

		for name, account := range table {
			if _, ok := account.(map[string]any); ok {
				set[proto+"."+name] = true
			}
		}
	}

	return set
}

func validate(tree map[string]any) error {
	known := accounts(tree)

	gateways, _ := tree["gateway"].([]any)
	for i, raw := range gateways {
		gw, _ := raw.(map[string]any)

		name, _ := gw["name"].(string)
		if name == "" {
			return invalid("gateway #%d has no name", i+1)
		}

		for _, dir := range []string{"inout", "in", "out"} {
			entries, _ := gw[dir].([]any)
			for j, rawEntry := range entries {
				entry, _ := rawEntry.(map[string]any)
				account, _ := entry["account"].(string)
				channel, _ := entry["channel"].(string)

				if account == "" || channel == "" {
					return invalid("gateway %q %s #%d needs account and channel", name, dir, j+1)
				}

				if !known[account] {
					return invalid("gateway %q references undefined account %q", name, account)
				}
			}
		}
	}

	return nil
}

// writeAtomic replaces path with data through a synced temporary file in the
// same directory, keeping the file mode. The rename is the commit point.
func writeAtomic(path string, data []byte) (err error) {
	info, err := os.Stat(path)
	if err != nil {
		return err
	}

	dir := filepath.Dir(path)

	tmp, err := os.CreateTemp(dir, "."+filepath.Base(path)+".tmp-*")
	if err != nil {
		return err
	}

	defer func() {
		if err != nil {
			err = errors.Join(err, os.Remove(tmp.Name()))
		}
	}()

	if _, err = tmp.Write(data); err != nil {
		return errors.Join(err, tmp.Close())
	}

	if err = tmp.Chmod(info.Mode().Perm()); err != nil {
		return errors.Join(err, tmp.Close())
	}

	if err = tmp.Sync(); err != nil {
		return errors.Join(err, tmp.Close())
	}

	if err = tmp.Close(); err != nil {
		return err
	}

	if err = os.Rename(tmp.Name(), path); err != nil {
		return err
	}

	d, err := os.Open(dir)
	if err != nil {
		return err
	}

	return errors.Join(d.Sync(), d.Close())
}
