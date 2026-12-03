package teleportfake_test

import (
	"context"
	"fmt"
	"slices"
	"sort"
	"strconv"
	"strings"
	"testing"
	"time"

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

func describeErr(err error) string {
	if err == nil {
		return "nil"
	}

	return "type=" + fmt.Sprintf("%T", trace.Unwrap(err)) +
		" not_found=" + boolString(trace.IsNotFound(err)) +
		" already_exists=" + boolString(trace.IsAlreadyExists(err)) +
		" bad_parameter=" + boolString(trace.IsBadParameter(err)) +
		" compare_failed=" + boolString(trace.IsCompareFailed(err)) +
		" msg=" + err.Error()
}

func boolString(b bool) string {
	return strconv.FormatBool(b)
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

	stored, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)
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
	c.Observef(t, "get-user-not-found", "%s", describeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}

	err = c.Client.DeleteUser(ctx, missing)
	c.Observef(t, "delete-user-not-found", "%s", describeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}

	_, err = c.Client.CreateUser(ctx, userV2(t, existingUser))
	c.Observef(t, "create-user-already-exists", "%s", describeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsAlreadyExists(err))
	}

	_, err = c.Client.GetRole(ctx, missing)
	c.Observef(t, "get-role-not-found", "%s", describeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsNotFound(err))
	}

	_, err = c.Client.CreateRole(ctx, existingRole)
	c.Observef(t, "create-role-already-exists", "%s", describeErr(err))
	if !c.IsLive() {
		require.True(t, trace.IsAlreadyExists(err))
	}

	err = c.Client.DeleteRole(ctx, missing)
	c.Observef(t, "delete-role-not-found", "%s", describeErr(err))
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
	c.Observef(t, "update-user-stale-revision", "rejected=%t %s", staleErr != nil, describeErr(staleErr))

	stored, err := c.Client.GetUser(ctx, name, false)
	require.NoError(t, err)
	c.Observef(t, "update-user-stale-revision-stored", "a=%v", stored.GetTraits()["a"])

	if !c.IsLive() {
		require.NoError(t, staleErr)
		require.Equal(t, []string{"3"}, stored.GetTraits()["a"])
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
