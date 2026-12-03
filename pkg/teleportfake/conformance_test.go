package teleportfake_test

import (
	"context"
	"slices"
	"sort"
	"strings"
	"testing"
	"time"

	"github.com/gravitational/teleport/api/client/proto"
	userspb "github.com/gravitational/teleport/api/gen/proto/go/teleport/users/v1"
	"github.com/gravitational/teleport/api/types"
	"github.com/gravitational/trace"
	"github.com/stretchr/testify/require"

	"github.com/conductorone/baton-teleport/pkg/teleportfake"
)

const loginTemplate = "{{internal.logins}}"

func testContext(t *testing.T) context.Context {
	t.Helper()

	ctx, cancel := context.WithTimeout(context.Background(), 30*time.Second)
	t.Cleanup(cancel)
	return ctx
}

func sortedTraitKeys(traits map[string][]string) string {
	keys := make([]string, 0, len(traits))
	for k := range traits {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	return strings.Join(keys, ",")
}

func userV2(t *testing.T, user types.User) *types.UserV2 {
	t.Helper()

	v2, ok := user.(*types.UserV2)
	require.True(t, ok)
	return v2
}

func TestConformanceUpdateUserReplacesOrMerges(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	role := c.CreateRole(t, "role", types.RoleSpecV6{})
	name := c.CreateUser(t, "user", []string{role}, map[string][]string{
		"a": {"original"},
		"b": {"kept"},
	})

	user, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)
	before := user.GetMetadata().Revision

	user.SetTraits(map[string][]string{"a": {"changed"}})
	updated, err := c.Client.UpdateUser(ctx, userV2(t, user))
	require.NoError(t, err)
	c.Observef(t, "update-user-response", "traits=%s revision_changed=%t",
		sortedTraitKeys(updated.GetTraits()), updated.GetMetadata().Revision != before)

	var stored types.User
	require.Eventually(t, func() bool {
		var getErr error
		stored, getErr = c.Client.GetUser(ctx, name, false)
		return getErr == nil && stored.GetMetadata().Revision != before
	}, 30*time.Second, 100*time.Millisecond)
	_, hasB := stored.GetTraits()["b"]
	c.Observef(t, "update-user-semantics", "mode=%s a=%v trait_b_present=%t roles=%v",
		map[bool]string{true: "merge", false: "replace"}[hasB], stored.GetTraits()["a"], hasB, stored.GetRoles())

	if !c.IsLive() {
		require.False(t, hasB)
		require.Equal(t, []string{"changed"}, stored.GetTraits()["a"])
		require.Equal(t, []string{role}, stored.GetRoles())
	}
}

func TestConformanceErrorCodes(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	role := c.CreateRole(t, "role", types.RoleSpecV6{})
	existing := c.CreateUser(t, "user", []string{role}, nil)
	missing := c.Name("missing")

	existingUser, err := c.Client.GetUser(ctx, existing, false)
	require.NoError(t, err)
	existingRole, err := c.Client.GetRole(ctx, role)
	require.NoError(t, err)

	_, err = c.Client.GetUser(ctx, missing, false)
	c.Observef(t, "get-user-not-found", "%s", teleportfake.DescribeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}

	err = c.Client.DeleteUser(ctx, missing)
	c.Observef(t, "delete-user-not-found", "%s", teleportfake.DescribeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}

	_, err = c.Client.CreateUser(ctx, userV2(t, existingUser))
	c.Observef(t, "create-user-already-exists", "%s", teleportfake.DescribeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsAlreadyExists(err))
	}

	_, err = c.Client.GetRole(ctx, missing)
	c.Observef(t, "get-role-not-found", "%s", teleportfake.DescribeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}

	_, err = c.Client.CreateRole(ctx, existingRole)
	c.Observef(t, "create-role-already-exists", "%s", teleportfake.DescribeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsAlreadyExists(err))
	}

	err = c.Client.DeleteRole(ctx, missing)
	c.Observef(t, "delete-role-not-found", "%s", teleportfake.DescribeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}
}

func TestConformanceStaleRevision(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	role := c.CreateRole(t, "role", types.RoleSpecV6{})
	name := c.CreateUser(t, "user", []string{role}, map[string][]string{"a": {"1"}})

	fresh, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)
	staleCopy, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)
	stale := userV2(t, staleCopy)

	fresh.SetTraits(map[string][]string{"a": {"2"}})
	_, err = c.Client.UpdateUser(ctx, userV2(t, fresh))
	require.NoError(t, err)

	stale.SetTraits(map[string][]string{"a": {"3"}})
	_, staleErr := c.Client.UpdateUser(ctx, stale)
	c.Observef(t, "update-user-stale-revision", "rejected=%t %s", staleErr != nil, teleportfake.DescribeErr(staleErr))

	stored, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)
	c.Observef(t, "update-user-stale-revision-stored", "a=%v", stored.GetTraits()["a"])

	if !c.IsLive() {
		require.True(t, trace.IsCompareFailed(staleErr))
		require.Equal(t, []string{"2"}, stored.GetTraits()["a"])
	}
}

func TestConformanceLoginTraitResolution(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	templated := c.CreateRole(t, "templated", types.RoleSpecV6{
		Allow: types.RoleConditions{Logins: []string{loginTemplate}},
	})
	literal := c.CreateRole(t, "literal", types.RoleSpecV6{
		Allow: types.RoleConditions{Logins: []string{"literal-login"}},
	})
	name := c.CreateUser(t, "user", []string{templated, literal}, map[string][]string{
		"logins": {"trait-login"},
	})

	stored, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)

	var allowed []string
	for _, roleName := range stored.GetRoles() {
		role, err := c.Client.GetRole(ctx, roleName)
		require.NoError(t, err)
		c.Observef(t, "role-allow-logins-roundtrip", "role=%s logins=%v", strings.TrimPrefix(roleName, c.Prefix+"-"), role.GetLogins(types.Allow))
		allowed = append(allowed, role.GetLogins(types.Allow)...)
	}

	resolved := resolveLogins(allowed, stored.GetLogins())
	c.Observef(t, "resolved-logins", "method=client-side-approximation user_logins_trait=%v resolved=%v",
		stored.GetLogins(), resolved)

	if !c.IsLive() {
		require.Equal(t, []string{"literal-login", "trait-login"}, resolved)
	}
}

func resolveLogins(allowed, logins []string) []string {
	var resolved []string
	for _, login := range allowed {
		if login == loginTemplate {
			resolved = append(resolved, logins...)
			continue
		}
		resolved = append(resolved, login)
	}

	sort.Strings(resolved)
	return slices.Compact(resolved)
}

func TestConformancePing(t *testing.T) {
	c := teleportfake.NewCluster(t)

	resp, err := c.Client.Ping(testContext(t))
	require.NoError(t, err)

	major, _, _ := strings.Cut(resp.ServerVersion, ".")
	c.Observef(t, "ping-response", "cluster_name_present=%t server_version_major=%s is_boring=%t license_expiry_present=%t features_present=%t",
		resp.ClusterName != "", major, resp.IsBoring, resp.LicenseExpiry != nil, resp.ServerFeatures != nil)
	require.NotEmpty(t, resp.ClusterName)
	require.NotEmpty(t, resp.ServerVersion)
}

func TestConformanceUserListPaging(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	role := c.CreateRole(t, "role", types.RoleSpecV6{})
	var users []string
	for _, suffix := range []string{"user-a", "user-b", "user-c"} {
		users = append(users, c.CreateUser(t, suffix, []string{role}, nil))
	}
	c.AwaitListed(t, users, []string{role})

	var token string
	pages, seen, sorted := 0, 0, true
	var previous string
	for {
		resp, err := c.Client.ListUsers(ctx, &userspb.ListUsersRequest{PageSize: 1, PageToken: token})
		require.NoError(t, err)
		if pages == 0 {
			c.Observef(t, "list-users-page-size-1", "returned=%d next_token_shape=%s", len(resp.Users), teleportfake.KeyShape(resp.NextPageToken))
		}
		for _, u := range resp.Users {
			if c.HasPrefix(u.GetName()) {
				seen++
			}
			sorted = sorted && u.GetName() >= previous
			previous = u.GetName()
		}
		pages++
		token = resp.NextPageToken
		if token == "" || pages > 1000 {
			break
		}
	}
	c.Observef(t, "list-users-walk", "pages_ge_prefixed=%t prefixed_seen=%d sorted_by_name=%t", pages >= 3, seen, sorted)
	require.Equal(t, 3, seen)

	all, err := c.Client.ListUsers(ctx, &userspb.ListUsersRequest{PageSize: 100000})
	c.Observef(t, "list-users-oversized-page", "%s returned_ge_3=%t next_token_shape=%s", teleportfake.DescribeErr(err), all != nil && len(all.Users) >= 3, shapeOf(all))
}

func shapeOf(resp *userspb.ListUsersResponse) string {
	if resp == nil {
		return "nil"
	}
	return teleportfake.KeyShape(resp.NextPageToken)
}

func TestConformanceRoleListPaging(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	var roles []string
	for _, suffix := range []string{"role-a", "role-b", "role-c"} {
		roles = append(roles, c.CreateRole(t, suffix, types.RoleSpecV6{}))
	}
	c.AwaitListed(t, nil, roles)

	startKey := ""
	pages, seen := 0, 0
	for {
		resp, err := c.Client.ListRoles(ctx, &proto.ListRolesRequest{Limit: 1, StartKey: startKey})
		require.NoError(t, err)
		if pages == 0 {
			c.Observef(t, "list-roles-limit-1", "returned=%d next_key_shape=%s", len(resp.Roles), teleportfake.KeyShape(resp.NextKey))
		}
		for _, r := range resp.Roles {
			if c.HasPrefix(r.GetName()) {
				seen++
			}
		}
		pages++
		startKey = resp.NextKey
		if startKey == "" || pages > 1000 {
			break
		}
	}
	c.Observef(t, "list-roles-walk", "pages_ge_prefixed=%t prefixed_seen=%d", pages >= 3, seen)
	require.Equal(t, 3, seen)

	all, err := c.Client.GetRoles(ctx)
	require.NoError(t, err)
	found := 0
	for _, r := range all {
		if c.HasPrefix(r.GetName()) {
			found++
		}
	}
	require.Equal(t, 3, found)
}

func TestConformanceCreateUserResponseAndToken(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	role := c.CreateRole(t, "role", types.RoleSpecV6{})
	user, err := types.NewUser(c.Name("user"))
	require.NoError(t, err)
	user.SetRoles([]string{role})
	user.SetTraits(map[string][]string{"logins": {"trait-login"}})

	created, err := c.Client.CreateUser(ctx, userV2(t, user))
	require.NoError(t, err)
	c.TrackUser(t, c.Name("user"))
	c.Observef(t, "create-user-response", "revision_present=%t created_by_present=%t user_type=%s status_locked=%t traits=%s roles=%v",
		created.GetMetadata().Revision != "", !created.GetCreatedBy().Time.IsZero(), created.GetUserType(),
		created.GetStatus().IsLocked, sortedTraitKeys(created.GetTraits()), created.GetRoles())

	token, err := c.Client.CreateResetPasswordToken(ctx, &proto.CreateResetPasswordTokenRequest{
		Name: user.GetName(),
		TTL:  proto.Duration(24 * time.Hour),
	})
	c.Observef(t, "create-reset-password-token", "%s", teleportfake.DescribeErr(err))
	if err == nil {
		c.Observef(t, "create-reset-password-token-shape", "url_present=%t url_has_invite_path=%t user_matches=%t",
			token.GetURL() != "", strings.Contains(token.GetURL(), "/web/"), token.GetUser() == user.GetName())
		require.NotEmpty(t, token.GetURL())
	}

	_, err = c.Client.CreateResetPasswordToken(ctx, &proto.CreateResetPasswordTokenRequest{
		Name: c.Name("missing"),
		TTL:  proto.Duration(time.Hour),
	})
	c.Observef(t, "create-reset-password-token-missing-user", "%s", teleportfake.DescribeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}
}

func TestConformanceReadAfterWriteLag(t *testing.T) {
	c := teleportfake.NewCluster(t)
	ctx := testContext(t)

	first := c.CreateRole(t, "role-a", types.RoleSpecV6{})
	second := c.CreateRole(t, "role-b", types.RoleSpecV6{})
	name := c.CreateUser(t, "user", []string{first, second}, nil)
	if c.IsLive() {
		time.Sleep(3 * time.Second)
	}

	user, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)
	user.SetRoles([]string{first})
	_, err = c.Client.UpdateUser(ctx, userV2(t, user))
	require.NoError(t, err)

	staleAfterUpdate, settleUpdate := pollUntil(func() bool {
		got, err := c.Client.GetUser(ctx, name, false)
		return err == nil && len(got.GetRoles()) == 1
	})
	c.Observef(t, "get-user-read-after-update", "stale_reads=%d settled_within_ms=%d", staleAfterUpdate, settleUpdate.Milliseconds())

	require.NoError(t, c.Client.DeleteUser(ctx, name))
	staleAfterDelete, settleDelete := pollUntil(func() bool {
		_, err := c.Client.GetUser(ctx, name, false)
		return trace.IsNotFound(err)
	})
	c.Observef(t, "get-user-read-after-delete", "stale_reads=%d settled_within_ms=%d", staleAfterDelete, settleDelete.Milliseconds())

	if !c.IsLive() {
		require.Zero(t, staleAfterUpdate)
		require.Zero(t, staleAfterDelete)
	}
}

func pollUntil(done func() bool) (int, time.Duration) {
	start := time.Now()
	stale := 0
	for !done() && time.Since(start) < 10*time.Second {
		stale++
		time.Sleep(50 * time.Millisecond)
	}
	return stale, time.Since(start)
}
