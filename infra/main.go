// Command infra is the Pulumi program for LastKey's production server: one
// DigitalOcean Droplet behind a reserved IP and a firewall, set up at first
// boot by cloud-init. Application releases don't go through Pulumi; the
// deploy workflow uploads them (see README.md).
package main

import (
	"errors"
	"net/url"
	"strconv"
	"strings"

	"github.com/pulumi/pulumi-digitalocean/sdk/v4/go/digitalocean"
	"github.com/pulumi/pulumi-random/sdk/v4/go/random"
	"github.com/pulumi/pulumi-tls/sdk/v5/go/tls"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi"
	"github.com/pulumi/pulumi/sdk/v3/go/pulumi/config"
)

func main() { pulumi.Run(build) }

func build(ctx *pulumi.Context) error {
	cfg := config.New(ctx, "")
	region := withDefault(cfg.Get("region"), "ams3")
	size := withDefault(cfg.Get("size"), "s-1vcpu-1gb")
	image := withDefault(cfg.Get("image"), "ubuntu-24-04-x64")
	domain := cfg.Require("domain")

	// Made once and kept in the state: they outlive any one server.
	hostKey, err := tls.NewPrivateKey(ctx, "host-key", &tls.PrivateKeyArgs{Algorithm: pulumi.String("ED25519")})
	if err != nil {
		return err
	}
	deployKey, err := tls.NewPrivateKey(ctx, "deploy-key", &tls.PrivateKeyArgs{Algorithm: pulumi.String("ED25519")})
	if err != nil {
		return err
	}
	sessionKey, err := random.NewRandomPassword(ctx, "session-key", &random.RandomPasswordArgs{
		Length: pulumi.Int(64), Special: pulumi.Bool(false),
	})
	if err != nil {
		return err
	}

	adminKey, err := digitalocean.NewSshKey(ctx, "admin", &digitalocean.SshKeyArgs{
		Name:      pulumi.String("lastkey-admin"),
		PublicKey: pulumi.String(cfg.Require("adminSshPublicKey")),
	})
	if err != nil {
		return err
	}

	userData := pulumi.All(
		cfg.GetSecret("databaseUrl"), cfg.GetSecret("googleClientId"), cfg.GetSecret("googleClientSecret"),
		sessionKey.Result, hostKey.PrivateKeyOpenssh, hostKey.PublicKeyOpenssh, deployKey.PublicKeyOpenssh,
	).ApplyT(func(v []any) (string, error) {
		db, id, secret := strings.TrimSpace(v[0].(string)), strings.TrimSpace(v[1].(string)), strings.TrimSpace(v[2].(string))
		if err := checkSettings(db, id, secret); err != nil {
			return "", err
		}
		return Server{
			Domain: domain,
			Env: map[string]string{
				"PUBLIC_URL":           "https://" + domain,
				"DATABASE_URL":         db,
				"GOOGLE_CLIENT_ID":     id,
				"GOOGLE_CLIENT_SECRET": secret,
				"SESSION_KEY":          v[3].(string),
			},
			HostKey:   KeyPair{Private: v[4].(string), Public: v[5].(string)},
			DeployKey: v[6].(string),
		}.CloudConfig()
	}).(pulumi.StringOutput)

	// Any change to the user data replaces the Droplet: it holds no data,
	// and a fresh server is easier to trust than a patched one.
	droplet, err := digitalocean.NewDroplet(ctx, "game", &digitalocean.DropletArgs{
		Name:       pulumi.String("lastkey-game"),
		Region:     pulumi.String(region),
		Size:       pulumi.String(size),
		Image:      pulumi.String(image),
		SshKeys:    pulumi.StringArray{adminKey.Fingerprint},
		UserData:   pulumi.ToSecret(userData).(pulumi.StringOutput),
		Monitoring: pulumi.Bool(true),
		Tags:       pulumi.StringArray{pulumi.String("lastkey")},
	})
	if err != nil {
		return err
	}
	dropletID := droplet.ID().ApplyT(func(id pulumi.ID) (int, error) { return strconv.Atoi(string(id)) }).(pulumi.IntOutput)

	// The address DNS points at. It outlives the Droplet and moves to its
	// replacement.
	ip, err := digitalocean.NewReservedIp(ctx, "ip", &digitalocean.ReservedIpArgs{Region: pulumi.String(region)})
	if err != nil {
		return err
	}
	if _, err := digitalocean.NewReservedIpAssignment(ctx, "ip-assignment", &digitalocean.ReservedIpAssignmentArgs{
		IpAddress: ip.IpAddress,
		DropletId: dropletID,
	}); err != nil {
		return err
	}

	// SSH is open to any address because deploys come from GitHub's
	// runners; only keys are accepted, and the deploy key can only deploy.
	anywhere := pulumi.StringArray{pulumi.String("0.0.0.0/0"), pulumi.String("::/0")}
	inbound := digitalocean.FirewallInboundRuleArray{}
	for _, port := range []string{"22", "80", "443"} {
		inbound = append(inbound, digitalocean.FirewallInboundRuleArgs{
			Protocol: pulumi.String("tcp"), PortRange: pulumi.String(port), SourceAddresses: anywhere,
		})
	}
	if _, err := digitalocean.NewFirewall(ctx, "firewall", &digitalocean.FirewallArgs{
		Name:         pulumi.String("lastkey-game"),
		DropletIds:   pulumi.IntArray{dropletID},
		InboundRules: inbound,
		OutboundRules: digitalocean.FirewallOutboundRuleArray{
			digitalocean.FirewallOutboundRuleArgs{Protocol: pulumi.String("tcp"), PortRange: pulumi.String("1-65535"), DestinationAddresses: anywhere},
			digitalocean.FirewallOutboundRuleArgs{Protocol: pulumi.String("udp"), PortRange: pulumi.String("1-65535"), DestinationAddresses: anywhere},
			digitalocean.FirewallOutboundRuleArgs{Protocol: pulumi.String("icmp"), DestinationAddresses: anywhere},
		},
	}); err != nil {
		return err
	}

	if _, err := digitalocean.NewProject(ctx, "project", &digitalocean.ProjectArgs{
		Name:        pulumi.String("LastKey"),
		Description: pulumi.String("The LastKey game server"),
		Purpose:     pulumi.String("Web Application"),
		Environment: pulumi.String("Production"),
		Resources:   pulumi.StringArray{droplet.DropletUrn, ip.ReservedIpUrn},
	}); err != nil {
		return err
	}

	ctx.Export("ip", ip.IpAddress)
	ctx.Export("url", pulumi.String("https://"+domain))
	// For the deploy workflow: the line its known_hosts file needs, and the
	// key it signs in with.
	ctx.Export("knownHosts", pulumi.All(ip.IpAddress, hostKey.PublicKeyOpenssh).ApplyT(func(v []any) string {
		return v[0].(string) + " " + strings.TrimSpace(v[1].(string))
	}))
	ctx.Export("deployKey", deployKey.PrivateKeyOpenssh) // secret
	return nil
}

// checkSettings catches a value pasted into the wrong setting at preview,
// before it replaces a working server. Errors never include the values:
// they are secrets.
func checkSettings(databaseURL, googleClientID, googleClientSecret string) error {
	if databaseURL != "" {
		u, err := url.Parse(databaseURL)
		if err != nil || (u.Scheme != "postgres" && u.Scheme != "postgresql") {
			return errors.New("databaseUrl must be a postgres:// connection string")
		}
		if strings.Contains(u.Hostname(), "-pooler.") {
			return errors.New("databaseUrl must be Neon's direct connection string, not the pooled one (its host has -pooler)")
		}
	}
	if googleClientID != "" && !strings.HasSuffix(googleClientID, ".apps.googleusercontent.com") {
		return errors.New("googleClientId must be the client ID, which ends in .apps.googleusercontent.com")
	}
	if (googleClientID == "") != (googleClientSecret == "") {
		return errors.New("set both googleClientId and googleClientSecret, or neither")
	}
	if strings.Contains(googleClientSecret, "://") {
		return errors.New("googleClientSecret must be the client secret, not a URL")
	}
	return nil
}

func withDefault(v, def string) string {
	if v == "" {
		return def
	}
	return v
}
