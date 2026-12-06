package main

import (
	"archive/tar"
	"bytes"
	"compress/gzip"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
	"time"
)

// deployTarget is a fake server for server/lastkey-deploy: a release
// directory, a sudo that only records the restart, and a health check that
// passes when the current release says it is healthy.
type deployTarget struct {
	t        *testing.T
	root     string
	bin      string
	booted   string // exists once the first boot has finished
	health   string
	restarts string
}

func newDeployTarget(t *testing.T) *deployTarget {
	d := &deployTarget{t: t, root: t.TempDir(), bin: t.TempDir()}
	if err := os.Mkdir(filepath.Join(d.root, "releases"), 0o755); err != nil {
		t.Fatal(err)
	}
	d.booted = filepath.Join(d.bin, "boot-finished")
	if err := os.WriteFile(d.booted, nil, 0o644); err != nil {
		t.Fatal(err)
	}
	d.restarts = filepath.Join(d.bin, "restarts")
	sudo := "#!/bin/sh\necho \"$*\" >> " + d.restarts + "\n"
	if err := os.WriteFile(filepath.Join(d.bin, "sudo"), []byte(sudo), 0o755); err != nil {
		t.Fatal(err)
	}
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		if b, _ := os.ReadFile(filepath.Join(d.root, "current", "health")); string(b) != "ok" {
			w.WriteHeader(http.StatusServiceUnavailable)
		}
	}))
	t.Cleanup(srv.Close)
	d.health = srv.URL
	return d
}

// run runs the script as sshd would for the given command.
func (d *deployTarget) run(command string, stdin []byte) (string, error) {
	cmd := exec.Command("bash", "server/lastkey-deploy")
	cmd.Env = append(os.Environ(),
		"PATH="+d.bin+":"+os.Getenv("PATH"),
		"SSH_ORIGINAL_COMMAND="+command,
		"LASTKEY_ROOT="+d.root,
		"LASTKEY_HEALTH_URL="+d.health,
		"LASTKEY_HEALTH_TRIES=2",
		"LASTKEY_BOOT_FINISHED="+d.booted,
		"LASTKEY_BOOT_WAIT=3",
	)
	cmd.Stdin = bytes.NewReader(stdin)
	out, err := cmd.CombinedOutput()
	return string(out), err
}

func (d *deployTarget) deploy(commit string, healthy bool) (string, error) {
	return d.run("deploy "+commit, release(d.t, healthy))
}

func (d *deployTarget) current() string {
	link, _ := os.Readlink(filepath.Join(d.root, "current"))
	return strings.TrimPrefix(link, "releases/")
}

func (d *deployTarget) restartCount() int {
	b, _ := os.ReadFile(d.restarts)
	for _, l := range strings.Split(strings.TrimSpace(string(b)), "\n") {
		if l != "" && l != "-n systemctl restart lastkey" {
			d.t.Fatalf("sudo ran %q", l)
		}
	}
	return strings.Count(string(b), "\n")
}

// release builds a release archive like the deploy workflow's.
func release(t *testing.T, healthy bool) []byte {
	files := map[string]string{"gamenode": "#!/bin/sh\n", "web/index.html": "<!doctype html>", "health": "ok"}
	if !healthy {
		files["health"] = "broken"
	}
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tw := tar.NewWriter(gz)
	for name, body := range files {
		mode := int64(0o644)
		if name == "gamenode" {
			mode = 0o755
		}
		if err := tw.WriteHeader(&tar.Header{Name: name, Mode: mode, Size: int64(len(body))}); err != nil {
			t.Fatal(err)
		}
		tw.Write([]byte(body))
	}
	tw.Close()
	gz.Close()
	return buf.Bytes()
}

func commit(n int) string { return fmt.Sprintf("%040x", n) }

func TestDeployAndRollBack(t *testing.T) {
	d := newDeployTarget(t)
	if out, err := d.deploy(commit(1), true); err != nil {
		t.Fatalf("first deploy: %v\n%s", err, out)
	}
	if d.current() != commit(1) || d.restartCount() != 1 {
		t.Fatalf("current %s after %d restarts", d.current(), d.restartCount())
	}
	if out, err := d.deploy(commit(2), true); err != nil {
		t.Fatalf("second deploy: %v\n%s", err, out)
	}
	if out, err := d.run("rollback", nil); err != nil || d.current() != commit(1) {
		t.Fatalf("rollback: %v, current %s\n%s", err, d.current(), out)
	}
	if out, err := d.run("rollback", nil); err != nil || d.current() != commit(2) {
		t.Fatalf("rolling back a rollback: %v, current %s\n%s", err, d.current(), out)
	}
}

func TestABrokenReleaseIsRolledBack(t *testing.T) {
	d := newDeployTarget(t)
	d.deploy(commit(1), true)
	out, err := d.deploy(commit(2), false)
	if err == nil {
		t.Fatal("a release that doesn't start must fail the deploy")
	}
	if d.current() != commit(1) {
		t.Fatalf("current is %s, want the previous release", d.current())
	}
	if !strings.Contains(out, "back on "+commit(1)) {
		t.Errorf("output: %s", out)
	}
	if d.restartCount() != 3 {
		t.Errorf("%d restarts, want 3 (deploy, broken deploy, back)", d.restartCount())
	}
}

func TestOldReleasesArePruned(t *testing.T) {
	d := newDeployTarget(t)
	for i := 1; i <= 8; i++ {
		if out, err := d.deploy(commit(i), true); err != nil {
			t.Fatalf("deploy %d: %v\n%s", i, err, out)
		}
	}
	entries, _ := os.ReadDir(filepath.Join(d.root, "releases"))
	if len(entries) != 5 {
		t.Fatalf("%d releases kept, want 5", len(entries))
	}
	if _, err := os.Stat(filepath.Join(d.root, "releases", commit(4), "gamenode")); err != nil {
		t.Error("the five most recent releases should be kept")
	}
}

func TestDeployRejectsBadRequests(t *testing.T) {
	d := newDeployTarget(t)
	for _, cmd := range []string{"", "deploy", "deploy ../../etc", "deploy " + commit(1) + " extra", "sh -c id", "rollback now", "deploy *"} {
		if _, err := d.run(cmd, release(t, true)); err == nil {
			t.Errorf("%q accepted", cmd)
		}
	}
	if _, err := d.run("rollback", nil); err == nil {
		t.Error("rollback with nothing deployed accepted")
	}

	// A release without the game node is refused before anything changes.
	var buf bytes.Buffer
	gz := gzip.NewWriter(&buf)
	tar.NewWriter(gz).Close()
	gz.Close()
	if _, err := d.run("deploy "+commit(1), buf.Bytes()); err == nil {
		t.Error("empty release accepted")
	}
	entries, _ := os.ReadDir(filepath.Join(d.root, "releases"))
	if len(entries) != 0 || d.restartCount() != 0 {
		t.Errorf("rejected requests left %d releases and %d restarts", len(entries), d.restartCount())
	}
}

// A deploy right after the server was replaced waits for its first boot.
func TestDeployWaitsForTheFirstBoot(t *testing.T) {
	d := newDeployTarget(t)
	os.Remove(d.booted)
	time.AfterFunc(1500*time.Millisecond, func() { os.WriteFile(d.booted, nil, 0o644) })
	out, err := d.deploy(commit(1), true)
	if err != nil || d.current() != commit(1) {
		t.Fatalf("deploy during the first boot: %v\n%s", err, out)
	}
	if !strings.Contains(out, "waiting for the server's first boot") {
		t.Errorf("output: %s", out)
	}
}

func TestDeployGivesUpOnAStuckFirstBoot(t *testing.T) {
	d := newDeployTarget(t)
	os.Remove(d.booted)
	if out, err := d.deploy(commit(1), true); err == nil || !strings.Contains(out, "hasn't finished") {
		t.Fatalf("deploy to a server that never finished booting: %v\n%s", err, out)
	}

	// Booted, but the setup failed before making the release directory.
	d = newDeployTarget(t)
	os.RemoveAll(filepath.Join(d.root, "releases"))
	if out, err := d.deploy(commit(1), true); err == nil || !strings.Contains(out, "setup failed") {
		t.Fatalf("deploy to a server whose setup failed: %v\n%s", err, out)
	}
}
