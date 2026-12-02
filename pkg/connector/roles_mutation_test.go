package connector

import (
	"testing"

	"github.com/gravitational/teleport/api/types"
	"github.com/stretchr/testify/require"
)

func newTestUser(t *testing.T, roles []string, logins []string) types.User {
	t.Helper()
	user, err := types.NewUser("alice")
	require.NoError(t, err)
	user.SetRoles(roles)
	user.SetLogins(logins)
	return user
}

func TestAddUserRolePreservesLogins(t *testing.T) {
	user := newTestUser(t, []string{"reviewer"}, []string{"alice"})

	addUserRole(user, "admin")

	require.ElementsMatch(t, []string{"reviewer", "admin"}, user.GetRoles())
	require.Equal(t, []string{"alice"}, user.GetLogins())
}

func TestAddUserRoleIsIdempotent(t *testing.T) {
	user := newTestUser(t, []string{"reviewer"}, nil)

	addUserRole(user, "reviewer")

	require.Equal(t, []string{"reviewer"}, user.GetRoles())
	require.Empty(t, user.GetLogins())
}

func TestRemoveUserRolePreservesLogins(t *testing.T) {
	user := newTestUser(t, []string{"reviewer", "admin"}, []string{"alice"})

	removeUserRole(user, "admin")

	require.Equal(t, []string{"reviewer"}, user.GetRoles())
	require.Equal(t, []string{"alice"}, user.GetLogins())
}

func TestRemoveUserRoleWithoutLoginsKeepsLoginsEmpty(t *testing.T) {
	user := newTestUser(t, []string{"reviewer", "admin"}, nil)

	removeUserRole(user, "admin")

	require.Equal(t, []string{"reviewer"}, user.GetRoles())
	require.Empty(t, user.GetLogins())
}

func TestRemoveUserRoleIsIdempotent(t *testing.T) {
	user := newTestUser(t, []string{"reviewer"}, []string{"alice"})

	removeUserRole(user, "admin")

	require.Equal(t, []string{"reviewer"}, user.GetRoles())
	require.Equal(t, []string{"alice"}, user.GetLogins())
}
