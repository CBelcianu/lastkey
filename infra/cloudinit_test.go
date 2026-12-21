package main

import (
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"

	"go.yaml.in/yaml/v3"
)

func testServer() Server {
	return Server{
		Domain: "lastkeygame.com",
		Env: map[string]string{
			"PUBLIC_URL":   "https://lastkeygame.com",
			"DATABASE_URL": "postgres://u:p@h/db?sslmode=require&channel_binding=require",
		},
		HostKey:   KeyPair{Private: "-----BEGIN OPENSSH PRIVATE KEY-----\nhost\n-----END OPENSSH PRIVATE KEY-----\n", Public: "ssh-ed25519 HOST\n"},
		DeployKey: "ssh-ed25519 DEPLOY\n",
	}
}

// parse renders s and reads the result back the way cloud-init would.
func parse(t *testing.T, s Server) (cfg cloudConfig, files map[string]file) {
	t.Helper()
	out, err := s.CloudConfig()
	if err != nil {
		t.Fatal(err)
	}
	if !strings.HasPrefix(out, "#cloud-config\n") {
		t.Fatal("cloud-init only reads user data that starts with #cloud-config")
	}
	if err := yaml.Unmarshal([]byte(out), &cfg); err != nil {
		t.Fatal(err)
	}
	files = map[string]file{}
	for _, f := range cfg.WriteFiles {
		files[f.Path] = f
	}
	return cfg, files
}

func TestServerSetup(t *testing.T) {
	cfg, files := parse(t, testServer())

	if cfg.SSHPasswordAuth || !cfg.SSHDeleteKeys || strings.Join(cfg.SSHGenKeyTypes, ",") != "ed25519" {
		t.Error("the server must use only the given host key, and keys only")
	}
	if cfg.SSHKeys["ed25519_public"] != "ssh-ed25519 HOST" || !strings.Contains(cfg.SSHKeys["ed25519_private"], "host") {
		t.Errorf("host key = %v", cfg.SSHKeys)
	}

	out, _ := testServer().CloudConfig()
	if !strings.Contains(out, `restrict,command="/usr/local/bin/lastkey-deploy" ssh-ed25519 DEPLOY`) {
		t.Error("the deploy key must be limited to the deploy command")
	}

	if f := files["/etc/lastkey/env"]; f.Permissions != "0600" {
		t.Error("the secrets must be readable by root only (systemd reads them before dropping privileges)")
	}
	for path, perm := range map[string]string{
		"/usr/local/bin/lastkey-deploy":  "0755",
		"/etc/sudoers.d/lastkey-deploy":  "0440",
		"/usr/local/sbin/lastkey-switch": "0755",
		"/usr/local/sbin/lastkey-setup":  "0700",
	} {
		if files[path].Permissions != perm {
			t.Errorf("%s: permissions %q, want %s", path, files[path].Permissions, perm)
		}
	}
	if len(cfg.RunCmd) != 1 || files[cfg.RunCmd[0]].Content == "" {
		t.Errorf("runcmd %v must run the setup script", cfg.RunCmd)
	}
}

func TestCaddyfile(t *testing.T) {
	_, files := parse(t, testServer())
	caddy := files["/etc/lastkey/Caddyfile"].Content
	for _, want := range []string{
		"lastkeygame.com {",
		"respond @private 404",
		"reverse_proxy 127.0.0.1:8080",
		"www.lastkeygame.com {",
		"redir https://lastkeygame.com{uri} permanent",
	} {
		if !strings.Contains(caddy, want) {
			t.Errorf("Caddyfile lacks %q:\n%s", want, caddy)
		}
	}
	for _, line := range strings.Split(caddy, "\n") {
		if f := strings.Fields(line); len(f) > 0 && f[0] == "log" {
			t.Error("the privacy notice promises no access logs")
		}
	}
}

func TestEnvFile(t *testing.T) {
	got, err := envFile(map[string]string{
		"B":     `a"b\c$d` + "`e",
		"A":     "postgres://u:p@h/db?x=1&y=2",
		"EMPTY": "",
	})
	if err != nil {
		t.Fatal(err)
	}
	want := "A=\"postgres://u:p@h/db?x=1&y=2\"\nB=\"a\\\"b\\\\c\\$d\\`e\"\n"
	if got != want {
		t.Errorf("got\n%s\nwant\n%s", got, want)
	}
	if _, err := envFile(map[string]string{"A": "x\ny"}); err == nil {
		t.Error("a line break would end the value early")
	}
}

func TestRejectsBadInput(t *testing.T) {
	for _, d := range []string{"", "lastkeygame.com {", "Lastkeygame.com", "localhost", "a..com"} {
		s := testServer()
		s.Domain = d
		if _, err := s.CloudConfig(); err == nil {
			t.Errorf("domain %q accepted", d)
		}
	}
	s := testServer()
	s.DeployKey = ""
	if _, err := s.CloudConfig(); err == nil {
		t.Error("no deploy key accepted")
	}
}

func TestScriptsParse(t *testing.T) {
	for _, name := range []string{"server/setup.sh", "server/lastkey-deploy", "server/lastkey-switch"} {
		if out, err := exec.Command("bash", "-n", name).CombinedOutput(); err != nil {
			t.Errorf("%s: %v\n%s", name, err, out)
		}
	}
}

// cloud-init's own schema check, where cloud-init is installed.
func TestCloudInitAcceptsTheConfig(t *testing.T) {
	if _, err := exec.LookPath("cloud-init"); err != nil {
		t.Skip("cloud-init isn't installed")
	}
	out, err := testServer().CloudConfig()
	if err != nil {
		t.Fatal(err)
	}
	path := filepath.Join(t.TempDir(), "user-data")
	if err := os.WriteFile(path, []byte(out), 0o600); err != nil {
		t.Fatal(err)
	}
	if msg, err := exec.Command("cloud-init", "schema", "--config-file", path).CombinedOutput(); err != nil {
		t.Fatalf("%v\n%s", err, msg)
	}
}
