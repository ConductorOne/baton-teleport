package teleportfake

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"fmt"
	"os"
	"regexp"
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
	listingTimeout = 45 * time.Second
)

var (
	deniedPattern = regexp.MustCompile(`action "([^"]+)" on "([^"]+)"`)
	uuidPattern   = regexp.MustCompile(`^[0-9a-f]{8}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{4}-[0-9a-f]{12}$`)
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
	t.Cleanup(func() { c.requireNoLeftovers(t) })

	return c
}

func (c *Cluster) ObserveErr(t *testing.T, behavior string, err error) {
	t.Helper()

	c.Observef(t, behavior, "%s", DescribeErr(err))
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

func (c *Cluster) RequireLive(t *testing.T, reason string) {
	t.Helper()

	if !c.IsLive() {
		t.Skipf("live-only probe: %s", reason)
	}
}

func (c *Cluster) CreateLock(t *testing.T, suffix, user string, expires *time.Time) (string, error) {
	t.Helper()

	c.requirePrefixed(t, user)
	name := c.Name(suffix)
	lock, err := types.NewLock(name, types.LockSpecV2{
		Target:  types.LockTarget{User: user},
		Message: "baton conformance probe",
		Expires: expires,
	})
	if err != nil {
		t.Fatalf("build lock %q: %v", name, err)
	}

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if err := c.Client.UpsertLock(ctx, lock); err != nil {
		return "", err
	}
	t.Cleanup(func() { c.deleteLock(t, name) })

	return name, nil
}

func (c *Cluster) TrackLock(t *testing.T, name string) {
	t.Helper()

	c.requirePrefixed(t, name)
	t.Cleanup(func() { c.deleteLock(t, name) })
}

func (c *Cluster) deleteLock(t *testing.T, name string) {
	t.Helper()

	c.requirePrefixed(t, name)
	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()
	if err := c.Client.DeleteLock(ctx, name); err != nil && !trace.IsNotFound(err) {
		t.Errorf("cleanup lock %q: %v", name, err)
	}
}

func (c *Cluster) AwaitListed(t *testing.T, users, roles []string) {
	t.Helper()

	deadline := time.Now().Add(listingTimeout)
	for {
		ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
		listedUsers, usersErr := c.Client.GetUsers(ctx, false)
		listedRoles, rolesErr := c.Client.GetRoles(ctx)
		cancel()
		if usersErr != nil || rolesErr != nil {
			t.Fatalf("list for visibility check: users=%v roles=%v", usersErr, rolesErr)
		}

		present := map[string]bool{}
		for _, u := range listedUsers {
			present[u.GetName()] = true
		}
		for _, r := range listedRoles {
			present[r.GetName()] = true
		}

		var missing []string
		for _, name := range append(append([]string{}, users...), roles...) {
			if !present[name] {
				missing = append(missing, name)
			}
		}
		if len(missing) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Fatalf("resources not visible in listings after %s: %v", listingTimeout, missing)
		}
		time.Sleep(time.Second)
	}
}

func (c *Cluster) requireNoLeftovers(t *testing.T) {
	t.Helper()

	deadline := time.Now().Add(listingTimeout)
	for {
		remaining := c.listPrefixed(t)
		if len(remaining) == 0 {
			return
		}
		if time.Now().After(deadline) {
			t.Errorf("resources with prefix %q remain after cleanup: %v", c.Prefix, remaining)
			return
		}
		time.Sleep(time.Second)
	}
}

func (c *Cluster) listPrefixed(t *testing.T) []string {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), callTimeout)
	defer cancel()

	var remaining []string
	users, err := c.Client.GetUsers(ctx, false)
	if err != nil {
		t.Errorf("leftover check: list users: %v", err)
		return nil
	}
	for _, u := range users {
		if c.HasPrefix(u.GetName()) {
			remaining = append(remaining, "user:"+u.GetName())
		}
	}

	roles, err := c.Client.GetRoles(ctx)
	if err != nil {
		t.Errorf("leftover check: list roles: %v", err)
		return nil
	}
	for _, r := range roles {
		if c.HasPrefix(r.GetName()) {
			remaining = append(remaining, "role:"+r.GetName())
		}
	}

	locks, _, err := c.Client.ListLocks(ctx, 0, "", &types.LockFilter{})
	if err == nil {
		for _, l := range locks {
			if c.HasPrefix(l.GetName()) {
				remaining = append(remaining, "lock:"+l.GetName())
			}
		}
	}

	return remaining
}

func DescribeErr(err error) string {
	if err == nil {
		return "nil"
	}

	if trace.IsAccessDenied(err) {
		return DescribeAccessDenied(err)
	}

	return fmt.Sprintf("type=%T not_found=%t already_exists=%t bad_parameter=%t compare_failed=%t not_implemented=%t msg=%s",
		trace.Unwrap(err), trace.IsNotFound(err), trace.IsAlreadyExists(err), trace.IsBadParameter(err),
		trace.IsCompareFailed(err), trace.IsNotImplemented(err), err.Error())
}

func DescribeAccessDenied(err error) string {
	match := deniedPattern.FindStringSubmatch(err.Error())
	if match == nil {
		return "access_denied verb=unparsed resource=unparsed"
	}
	return fmt.Sprintf("access_denied verb=%s resource=%s", match[1], match[2])
}

func KeyShape(key string) string {
	switch {
	case key == "":
		return "empty"
	case uuidPattern.MatchString(key):
		return "uuid"
	case strings.Contains(key, "/"):
		return fmt.Sprintf("path len=%d", len(key))
	default:
		return fmt.Sprintf("opaque len=%d", len(key))
	}
}
