package logins

import (
	"errors"
	"fmt"
	"regexp"
	"slices"
	"strings"
	"time"
)

// Defaults of the sshLogins section.
const (
	DefaultBacklog = 7 * 24 * time.Hour
	DefaultKeyMap  = "/etc/upgradoor/ssh-keys.json"
)

// Config is the sshLogins section of agent.yaml.
type Config struct {
	// Enabled reads the SSH logins from the journal and reports them. Off,
	// nothing is read or sent.
	Enabled bool `yaml:"enabled"`
	// Backlog is how far back the journal is read when the history starts
	// (default 168h).
	Backlog time.Duration `yaml:"backlog"`
	// KeyMap is the file "upgradoor ssh-keymap" writes.
	KeyMap string `yaml:"keyMap"`
	// IgnoreKeys are the fingerprints (SHA256:...) of keys whose logins are
	// left out of the history, such as that of a service that logs in every
	// few seconds.
	IgnoreKeys []string `yaml:"ignoreKeys"`
}

// keyFingerprint is the form of an OpenSSH SHA256 key fingerprint.
var keyFingerprint = regexp.MustCompile(`^SHA256:[A-Za-z0-9+/]{43}$`)

// IgnoresKey reports whether the logins of the key with fingerprint are left out.
func (c *Config) IgnoresKey(fingerprint string) bool {
	return slices.Contains(c.IgnoreKeys, fingerprint)
}

// ApplyDefaults fills the unset fields.
func (c *Config) ApplyDefaults() {
	if c.Backlog <= 0 {
		c.Backlog = DefaultBacklog
	}

	if c.KeyMap == "" {
		c.KeyMap = DefaultKeyMap
	}
}

// Validate checks the key map path and the ignored keys.
func (c *Config) Validate() error {
	if c.KeyMap != "" && !strings.HasPrefix(c.KeyMap, "/") {
		return errors.New("sshLogins.keyMap must be an absolute path")
	}

	for _, key := range c.IgnoreKeys {
		if !keyFingerprint.MatchString(key) {
			return fmt.Errorf("sshLogins.ignoreKeys: %q is not a SHA256 key fingerprint", key)
		}
	}

	return nil
}
