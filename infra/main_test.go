package main

import (
	"strings"
	"sync"
	"testing"

	"github.com/pulumi/pulumi/sdk/v3/go/common/resource"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
)

// mocks stands in for the cloud: resources echo their inputs, plus the
// outputs the program reads from them.
type mocks struct {
	mu        sync.Mutex
	resources map[string]resource.PropertyMap // by type token
}

func (m *mocks) NewResource(args pulumi.MockResourceArgs) (string, resource.PropertyMap, error) {
	out := args.Inputs.Copy()
	set := func(k, v string) { out[resource.PropertyKey(k)] = resource.NewStringProperty(v) }
	switch args.TypeToken {
	case "tls:index/privateKey:PrivateKey":
		set("privateKeyOpenssh", "PRIVATE "+args.Name)
		set("publicKeyOpenssh", "ssh-ed25519 "+args.Name+"\n")
	case "random:index/randomPassword:RandomPassword":
		set("result", strings.Repeat("s", 64))
	case "digitalocean:index/sshKey:SshKey":
		set("fingerprint", "aa:bb")
	case "digitalocean:index/droplet:Droplet":
		set("dropletUrn", "do:droplet:42")
	case "digitalocean:index/reservedIp:ReservedIp":
		set("ipAddress", "203.0.113.7")
		set("reservedIpUrn", "do:reservedip:203.0.113.7")
	}
	m.mu.Lock()
	m.resources[args.TypeToken] = out
	m.mu.Unlock()
	id := args.Name + "-id"
	if args.TypeToken == "digitalocean:index/droplet:Droplet" {
		id = "42" // DigitalOcean's IDs are numbers
	}
	return id, out, nil
}

func (m *mocks) Call(pulumi.MockCallArgs) (resource.PropertyMap, error) {
	return resource.PropertyMap{}, nil
}

func TestProgram(t *testing.T) {
	m := &mocks{resources: map[string]resource.PropertyMap{}}
	err := pulumi.RunErr(build, pulumi.WithMocks("lastkey", "prod", m), func(info *pulumi.RunInfo) {
		info.Config = map[string]string{
			"lastkey:domain":            "lastkeygame.com",
			"lastkey:adminSshPublicKey": "ssh-ed25519 ADMIN",
			"lastkey:databaseUrl":       "postgres://neon/db",
		}
		info.ConfigSecretKeys = []string{"lastkey:databaseUrl"}
	})
	if err != nil {
		t.Fatal(err)
	}

	droplet := m.resources["digitalocean:index/droplet:Droplet"]
	if droplet["region"].StringValue() != "fra1" || droplet["size"].StringValue() != "s-1vcpu-1gb" {
		t.Errorf("droplet in %v, size %v", droplet["region"], droplet["size"])
	}
	ud := droplet["userData"]
	if !ud.IsSecret() {
		t.Fatal("the user data holds secrets and must be stored as one")
	}
	userData := ud.SecretValue().Element.StringValue()
	for _, want := range []string{
		`DATABASE_URL="postgres://neon/db"`,
		`PUBLIC_URL="https://lastkeygame.com"`,
		`SESSION_KEY="` + strings.Repeat("s", 64) + `"`,
		"ed25519_private: PRIVATE host-key",
		"ssh-ed25519 deploy-key",
	} {
		if !strings.Contains(userData, want) {
			t.Errorf("user data lacks %q", want)
		}
	}
	if strings.Contains(userData, "GOOGLE_CLIENT_ID") {
		t.Error("unset settings must be left out, so the feature is off")
	}

	fw := m.resources["digitalocean:index/firewall:Firewall"]
	var ports []string
	for _, r := range fw["inboundRules"].ArrayValue() {
		ports = append(ports, r.ObjectValue()["portRange"].StringValue())
	}
	if strings.Join(ports, ",") != "22,80,443" {
		t.Errorf("inbound ports %v, want only 22, 80 and 443", ports)
	}

	assign := m.resources["digitalocean:index/reservedIpAssignment:ReservedIpAssignment"]
	if assign["ipAddress"].StringValue() != "203.0.113.7" {
		t.Errorf("reserved IP assignment %v", assign)
	}
}
