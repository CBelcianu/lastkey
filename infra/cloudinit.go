package main

import (
	"bytes"
	"embed"
	"errors"
	"fmt"
	"maps"
	"regexp"
	"slices"
	"strings"
	"text/template"

	"go.yaml.in/yaml/v3"
)

// The server's files, as they will be installed. See server/setup.sh for
// what happens at first boot.
//
//go:embed server
var serverFiles embed.FS

// Server is what a new server is given at first boot. The server is set up
// once, from this, and replaced rather than changed.
type Server struct {
	Domain string
	// Env is the game node's environment. Empty values are left out, which
	// turns the matching feature off (see server/cmd/gamenode).
	Env map[string]string
	// HostKey is the server's own SSH key. It is made once and kept in the
	// Pulumi state, so replacing the server doesn't change its fingerprint
	// and deploys keep trusting it.
	HostKey KeyPair
	// DeployKey is the public key that may install releases, and nothing else.
	DeployKey string
}

// KeyPair is an ed25519 key in OpenSSH format.
type KeyPair struct{ Private, Public string }

var hostname = regexp.MustCompile(`^([a-z0-9]([a-z0-9-]*[a-z0-9])?\.)+[a-z]{2,}$`)

// CloudConfig renders the cloud-init user data that sets the server up.
func (s Server) CloudConfig() (string, error) {
	if !hostname.MatchString(s.Domain) {
		return "", fmt.Errorf("domain %q is not a host name", s.Domain)
	}
	if s.HostKey.Private == "" || s.HostKey.Public == "" || s.DeployKey == "" {
		return "", errors.New("the host key and the deploy key are required")
	}
	env, err := envFile(s.Env)
	if err != nil {
		return "", err
	}
	caddyfile, err := render("server/Caddyfile", s)
	if err != nil {
		return "", err
	}

	cfg := cloudConfig{
		SSHPasswordAuth: false,
		DisableRoot:     false, // administrators sign in as root, with a key
		SSHDeleteKeys:   true,
		// Only ed25519, which the key above already provides.
		SSHGenKeyTypes: []string{"ed25519"},
		SSHKeys: map[string]string{
			"ed25519_private": s.HostKey.Private,
			"ed25519_public":  strings.TrimSpace(s.HostKey.Public),
		},
		Users: []any{
			"default",
			user{Name: "lastkey", System: true, Shell: "/usr/sbin/nologin"},
			user{Name: "deploy", Shell: "/bin/bash", LockPassword: true, AuthorizedKeys: []string{
				`restrict,command="/usr/local/bin/lastkey-deploy" ` + strings.TrimSpace(s.DeployKey),
			}},
		},
		WriteFiles: []file{
			{Path: "/etc/lastkey/env", Permissions: "0600", Content: env},
			{Path: "/etc/lastkey/Caddyfile", Permissions: "0644", Content: caddyfile},
			{Path: "/etc/systemd/system/lastkey@.service", Permissions: "0644", Content: read("server/lastkey@.service")},
			{Path: "/usr/local/bin/lastkey-deploy", Permissions: "0755", Content: read("server/lastkey-deploy")},
			{Path: "/usr/local/sbin/lastkey-switch", Permissions: "0755", Content: read("server/lastkey-switch")},
			{Path: "/etc/sudoers.d/lastkey-deploy", Permissions: "0440",
				Content: "deploy ALL=(root) NOPASSWD: /usr/local/sbin/lastkey-switch\n"},
			{Path: "/usr/local/sbin/lastkey-setup", Permissions: "0700", Content: read("server/setup.sh")},
		},
		RunCmd: []string{"/usr/local/sbin/lastkey-setup"},
	}
	out, err := yaml.Marshal(cfg)
	if err != nil {
		return "", err
	}
	return "#cloud-config\n" + string(out), nil
}

type cloudConfig struct {
	SSHPasswordAuth bool              `yaml:"ssh_pwauth"`
	DisableRoot     bool              `yaml:"disable_root"`
	SSHDeleteKeys   bool              `yaml:"ssh_deletekeys"`
	SSHGenKeyTypes  []string          `yaml:"ssh_genkeytypes"`
	SSHKeys         map[string]string `yaml:"ssh_keys"`
	Users           []any             `yaml:"users"`
	WriteFiles      []file            `yaml:"write_files"`
	RunCmd          []string          `yaml:"runcmd"`
}

type user struct {
	Name           string   `yaml:"name"`
	System         bool     `yaml:"system,omitempty"`
	Shell          string   `yaml:"shell"`
	LockPassword   bool     `yaml:"lock_passwd,omitempty"`
	AuthorizedKeys []string `yaml:"ssh_authorized_keys,omitempty"`
}

type file struct {
	Path        string `yaml:"path"`
	Permissions string `yaml:"permissions"`
	Content     string `yaml:"content"`
}

// envFile writes env in systemd's EnvironmentFile format, every value
// double-quoted so that no character in a secret is read as syntax.
func envFile(env map[string]string) (string, error) {
	var b strings.Builder
	for _, k := range slices.Sorted(maps.Keys(env)) {
		v := env[k]
		if v == "" {
			continue
		}
		if strings.ContainsAny(v, "\n\r") {
			return "", fmt.Errorf("%s contains a line break", k)
		}
		r := strings.NewReplacer(`\`, `\\`, `"`, `\"`, "`", "\\`", `$`, `\$`)
		fmt.Fprintf(&b, "%s=\"%s\"\n", k, r.Replace(v))
	}
	return b.String(), nil
}

func read(name string) string {
	b, err := serverFiles.ReadFile(name)
	if err != nil {
		panic(err) // embedded at build time
	}
	return string(b)
}

func render(name string, data any) (string, error) {
	t, err := template.New(name).Option("missingkey=error").Parse(read(name))
	if err != nil {
		return "", err
	}
	var b bytes.Buffer
	if err := t.Execute(&b, data); err != nil {
		return "", err
	}
	return b.String(), nil
}
