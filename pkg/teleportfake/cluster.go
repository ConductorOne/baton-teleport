package teleportfake

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"strings"
	"testing"
	"time"

	"github.com/gravitational/teleport/api/types"
	"github.com/gravitational/trace"

	"github.com/conductorone/baton-teleport/pkg/client"
)

const (
	EnvLive         = "BATON_TELEPORT_CONFORMANCE_LIVE"
	EnvProxy        = "BATON_TELEPORT_CONFORMANCE_PROXY"
	EnvIdentityFile = "BATON_TELEPORT_CONFORMANCE_IDENTITY_FILE"

	resourcePrefix = "baton-conformance-"
	callTimeout    = 30 * time.Second
)

type Cluster struct {
	Client       *client.TeleportClient
	Fake         *Server
	Prefix       string
	Addr         string
	IdentityPath string
}

func NewCluster(t *testing.T) *Cluster {
	t.Helper()

	suffix := make([]byte, 4)
	if _, err := rand.Read(suffix); err != nil {
		t.Fatalf("generate resource prefix: %v", err)
	}
	c := &Cluster{Prefix: resourcePrefix + hex.EncodeToString(suffix)}

	if os.Getenv(EnvLive) != "1" {
		c.Fake = Start(t)
		c.Addr = c.Fake.Addr()
		c.IdentityPath = c.Fake.IdentityPath()
		c.Client = c.Fake.NewClient(t)
		return c
	}

	c.Addr = os.Getenv(EnvProxy)
	c.IdentityPath = os.Getenv(EnvIdentityFile)
	var missing []string
	if c.Addr == "" {
		missing = append(missing, EnvProxy)
	}
	if c.IdentityPath == "" {
		missing = append(missing, EnvIdentityFile)
	}
	if len(missing) > 0 {
		t.Fatalf("live conformance mode (%s=1) requires %s", EnvLive, strings.Join(missing, " and "))
	}

	live, err := client.New(context.Background(), c.Addr, c.IdentityPath, "")
	if err != nil {
		t.Fatalf("connect to live cluster: %v", err)
	}
	t.Cleanup(func() { _ = live.Close() })
	c.Client = live

	return c
}

func (c *Cluster) IsLive() bool {
	return c.Fake == nil
}

func (c *Cluster) RequireFake(t *testing.T, reason string) *Server {
	t.Helper()

	if c.IsLive() {
		t.Skipf("fake-only test: %s", reason)
	}
	return c.Fake
}

func (c *Cluster) Name(suffix string) string {
	return c.Prefix + "-" + suffix
}

func (c *Cluster) HasPrefix(name string) bool {
	return strings.HasPrefix(name, c.Prefix+"-")
}

func (c *Cluster) Observef(t *testing.T, behavior, format string, args ...any) {
	t.Helper()

	result := strings.NewReplacer("\n", " ", "\r", " ").Replace(fmt.Sprintf(format, args...))
	t.Logf("CONFORMANCE behavior=%s result=%s", behavior, result)
}

func (c *Cluster) CreateRole(t *testing.T, suffix string, spec types.RoleSpecV6) string {
	t.Helper()

	name := c.Name(suffix)
	role, err := types.NewRole(name, spec)
	if err != nil {
		t.Fatalf("build role %q: %v", name, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if _, err := c.Client.CreateRole(ctx, role); err != nil {
		t.Fatalf("create role %q: %v", name, err)
	}
	t.Cleanup(func() { c.deleteRole(t, name) })

	return name
}

func (c *Cluster) CreateUser(t *testing.T, suffix string, roles []string, traits map[string][]string) string {
	t.Helper()

	name := c.Name(suffix)
	user, err := types.NewUser(name)
	if err != nil {
		t.Fatalf("build user %q: %v", name, err)
	}
	user.SetRoles(roles)
	user.SetTraits(traits)
	userV2, ok := user.(*types.UserV2)
	if !ok {
		t.Fatalf("unexpected user type %T", user)
	}

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if _, err := c.Client.CreateUser(ctx, userV2); err != nil {
		t.Fatalf("create user %q: %v", name, err)
	}
	t.Cleanup(func() { c.deleteUser(t, name) })

	return name
}

func (c *Cluster) TrackUser(t *testing.T, name string) {
	t.Helper()

	c.requirePrefixed(t, name)
	t.Cleanup(func() { c.deleteUser(t, name) })
}

func (c *Cluster) deleteUser(t *testing.T, name string) {
	t.Helper()

	c.requirePrefixed(t, name)
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if err := c.Client.DeleteUser(ctx, name); err != nil && !trace.IsNotFound(err) {
		t.Errorf("cleanup user %q: %v", name, err)
	}
}

func (c *Cluster) deleteRole(t *testing.T, name string) {
	t.Helper()

	c.requirePrefixed(t, name)
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if err := c.Client.DeleteRole(ctx, name); err != nil && !trace.IsNotFound(err) {
		t.Errorf("cleanup role %q: %v", name, err)
	}
}

func (c *Cluster) requirePrefixed(t *testing.T, name string) {
	t.Helper()

	if !c.HasPrefix(name) {
		t.Fatalf("refusing to touch %q: name does not use prefix %q", name, c.Prefix)
	}
}
